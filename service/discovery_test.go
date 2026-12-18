package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestChatieDiscoveryReporter(t *testing.T) {
	var (
		mu             sync.Mutex
		sawAuthHeader  string
		sawSubprotocol string
		sawHeartbeats  atomic.Int32
		connCount      atomic.Int32
		dropFirst      atomic.Bool
	)
	dropFirst.Store(true)

	upgrader := websocket.Upgrader{
		Subprotocols: []string{"io|0.0.1"},
		CheckOrigin:  func(*http.Request) bool { return true },
	}
	rpcResultCh := make(chan chatieJSONRPCResponse, 4)

	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sawAuthHeader = r.Header.Get("Authorization")
		sawSubprotocol = strings.Join(websocket.Subprotocols(r), ",")
		mu.Unlock()

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("Upgrade failed: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()

		n := connCount.Add(1)
		if n == 1 && dropFirst.Load() {
			// Trigger immediate reconnect test on first connect.
			_ = conn.Close()
			return
		}

		// Query hostieGrpcPort and ding.
		_ = conn.WriteJSON(map[string]interface{}{
			"name": "jsonrpc",
			"payload": map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      42,
				"method":  "hostieGrpcPort",
			},
		})
		_ = conn.WriteJSON(map[string]interface{}{
			"name": "jsonrpc",
			"payload": map[string]interface{}{
				"jsonrpc": "2.0",
				"id":      43,
				"method":  "unknownMethod",
			},
		})

		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var ev chatieIOEvent
			if err := json.Unmarshal(raw, &ev); err != nil {
				continue
			}
			switch ev.Name {
			case "heartbeat":
				sawHeartbeats.Add(1)
			case "jsonrpc":
				var resp chatieJSONRPCResponse
				if err := json.Unmarshal(ev.Payload, &resp); err == nil {
					rpcResultCh <- resp
				}
			}
		}
	}))
	defer wsSrv.Close()

	wsURL := "ws" + strings.TrimPrefix(wsSrv.URL, "http")
	connectedCh := make(chan struct{}, 4)
	reporter := NewChatieDiscoveryReporter(ChatieDiscoveryOptions{
		URL:               wsURL,
		HeartbeatInterval: 25 * time.Millisecond,
		ReconnectMin:      15 * time.Millisecond,
		ReconnectMax:      40 * time.Millisecond,
		OnStateChange: func(state string, _ error) {
			if state == "connected" {
				select {
				case connectedCh <- struct{}{}:
				default:
				}
			}
		},
	})

	err := reporter.Start(context.Background(), DiscoveryEndpoint{
		Token: "insecure_chatie-tok",
		Host:  "127.0.0.1",
		Port:  8788,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := reporter.Stop(ctx); err != nil {
			t.Errorf("Stop failed: %v", err)
		}
	}()

	var gotPort, gotMethodErr bool
	deadline := time.After(3 * time.Second)
	for !gotPort || !gotMethodErr || sawHeartbeats.Load() < 1 {
		select {
		case resp := <-rpcResultCh:
			switch string(resp.ID) {
			case "42":
				if resp.Error != nil || resp.Result != float64(8788) {
					t.Fatalf("port rpc response = %+v", resp)
				}
				gotPort = true
			case "43":
				if resp.Error == nil || resp.Error.Code != -32601 {
					t.Fatalf("unknown method response = %+v", resp)
				}
				gotMethodErr = true
			}
		case <-time.After(20 * time.Millisecond):
		case <-deadline:
			t.Fatalf("timed out (gotPort=%t gotErr=%t hb=%d conns=%d)", gotPort, gotMethodErr, sawHeartbeats.Load(), connCount.Load())
		}
	}

	mu.Lock()
	auth := sawAuthHeader
	sub := sawSubprotocol
	mu.Unlock()
	if auth != "Token insecure_chatie-tok" {
		t.Fatalf("Authorization header = %q", auth)
	}
	if !strings.Contains(sub, "io|0.0.1") {
		t.Fatalf("subprotocol = %q", sub)
	}
	if connCount.Load() < 2 {
		t.Fatalf("expected reconnect after first drop, connCount = %d", connCount.Load())
	}
}

func TestHTTPDiscoveryReporter(t *testing.T) {
	var (
		mu             sync.Mutex
		registerBody   DiscoveryEndpoint
		registerHeader string
		heartbeats     atomic.Int32
		deregistered   atomic.Bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var ep DiscoveryEndpoint
		_ = json.Unmarshal(body, &ep)

		switch r.URL.Path {
		case "/register":
			mu.Lock()
			registerBody = ep
			registerHeader = r.Header.Get("X-Custom")
			mu.Unlock()
		case "/heartbeat":
			heartbeats.Add(1)
		case "/deregister":
			deregistered.Store(true)
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	reporter := NewHTTPDiscoveryReporter(HTTPDiscoveryOptions{
		RegisterURL:       srv.URL + "/register",
		HeartbeatURL:      srv.URL + "/heartbeat",
		DeregisterURL:     srv.URL + "/deregister",
		HeartbeatInterval: 20 * time.Millisecond,
		Headers:           http.Header{"X-Custom": {"yes"}},
	})
	ep := DiscoveryEndpoint{
		Token: "http-tok",
		Host:  "10.0.0.2",
		Port:  9001,
		TLS:   true,
	}
	if err := reporter.Start(context.Background(), ep); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for heartbeats.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if heartbeats.Load() < 2 {
		t.Fatalf("expected >= 2 heartbeats, got %d", heartbeats.Load())
	}

	if err := reporter.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !deregistered.Load() {
		t.Fatal("deregister endpoint was not called on Stop")
	}

	mu.Lock()
	gotEP := registerBody
	gotHdr := registerHeader
	mu.Unlock()
	if gotEP.Token != "http-tok" || gotEP.Port != 9001 || !gotEP.TLS || gotHdr != "yes" {
		t.Fatalf("register payload = %+v header=%q", gotEP, gotHdr)
	}
}
