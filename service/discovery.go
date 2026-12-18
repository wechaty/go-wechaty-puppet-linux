package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// DefaultChatieDiscoveryURL is the public Wechaty Chatie service discovery WebSocket endpoint.
	DefaultChatieDiscoveryURL = "wss://api.chatie.io/v0/websocket"

	defaultChatieSubprotocol      = "io|0.0.1"
	defaultDiscoveryHeartbeat     = 30 * time.Second
	defaultDiscoveryReconnectMin  = 1 * time.Second
	defaultDiscoveryReconnectMax  = 30 * time.Second
	defaultDiscoveryWriteWait     = 10 * time.Second
	defaultDiscoveryHTTPTimeout   = 10 * time.Second
)

// DiscoveryEndpoint describes the running Puppet Service endpoint reported to a registry.
type DiscoveryEndpoint struct {
	Token    string            `json:"token"`
	Host     string            `json:"host,omitempty"`
	Port     int               `json:"port"`
	TLS      bool              `json:"tls"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// DiscoveryReporter reports the running Puppet Service endpoint to a discovery
// registry or control plane and keeps the registration alive until Stop.
type DiscoveryReporter interface {
	Start(ctx context.Context, ep DiscoveryEndpoint) error
	Stop(ctx context.Context) error
}

// ChatieDiscoveryOptions configures ChatieDiscoveryReporter.
type ChatieDiscoveryOptions struct {
	// URL overrides DefaultChatieDiscoveryURL.
	URL string
	// HeartbeatInterval controls how often io heartbeat frames are sent (default 30s).
	HeartbeatInterval time.Duration
	// ReconnectMin is the initial reconnect backoff delay (default 1s).
	ReconnectMin time.Duration
	// ReconnectMax caps exponential reconnect backoff (default 30s).
	ReconnectMax time.Duration
	// Dialer optionally overrides the WebSocket dialer (useful for custom TLS or tests).
	Dialer *websocket.Dialer
	// Logger receives non-fatal diagnostic logs.
	Logger Logger
	// OnStateChange optionally observes connection state transitions ("connected", "disconnected", "stopped").
	OnStateChange func(state string, err error)
}

// ChatieDiscoveryReporter maintains a WebSocket control channel to api.chatie.io
// (or a compatible registry) using subprotocol "io|0.0.1" and responds to
// JSON-RPC port queries from Wechaty puppet-service resolvers.
type ChatieDiscoveryReporter struct {
	opts ChatieDiscoveryOptions

	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

// NewChatieDiscoveryReporter creates a reporter targeting Chatie WebSocket discovery.
func NewChatieDiscoveryReporter(opts ChatieDiscoveryOptions) *ChatieDiscoveryReporter {
	if opts.URL == "" {
		opts.URL = DefaultChatieDiscoveryURL
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultDiscoveryHeartbeat
	}
	if opts.ReconnectMin <= 0 {
		opts.ReconnectMin = defaultDiscoveryReconnectMin
	}
	if opts.ReconnectMax <= 0 {
		opts.ReconnectMax = defaultDiscoveryReconnectMax
	}
	if opts.ReconnectMax < opts.ReconnectMin {
		opts.ReconnectMax = opts.ReconnectMin
	}
	return &ChatieDiscoveryReporter{opts: opts}
}

type chatieIOEvent struct {
	Name    string          `json:"name"`
	Payload json.RawMessage `json:"payload"`
}

type chatieJSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type chatieJSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type chatieJSONRPCResponse struct {
	JSONRPC string               `json:"jsonrpc"`
	ID      json.RawMessage      `json:"id"`
	Result  interface{}          `json:"result,omitempty"`
	Error   *chatieJSONRPCError  `json:"error,omitempty"`
}

// Start opens the Chatie WebSocket discovery loop and keeps it running in the
// background until Stop is called or ctx is canceled.
func (r *ChatieDiscoveryReporter) Start(ctx context.Context, ep DiscoveryEndpoint) error {
	if strings.TrimSpace(ep.Token) == "" {
		return errors.New("service: discovery endpoint requires a non-empty token")
	}
	if ep.Port <= 0 {
		return fmt.Errorf("service: discovery endpoint requires a positive port, got %d", ep.Port)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return errors.New("service: ChatieDiscoveryReporter already started")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	loopCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	r.cancel = cancel
	r.done = done

	go r.run(loopCtx, ep, done)
	return nil
}

// Stop terminates the Chatie discovery loop and waits briefly for cleanup.
func (r *ChatieDiscoveryReporter) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	r.cancel = nil
	r.done = nil
	r.mu.Unlock()

	if cancel == nil {
		return nil
	}
	cancel()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *ChatieDiscoveryReporter) notifyState(state string, err error) {
	if r.opts.OnStateChange != nil {
		r.opts.OnStateChange(state, err)
	}
}

func (r *ChatieDiscoveryReporter) logf(format string, args ...any) {
	if r.opts.Logger != nil {
		r.opts.Logger.Printf(format, args...)
	}
}

func (r *ChatieDiscoveryReporter) dialer() *websocket.Dialer {
	if r.opts.Dialer != nil {
		d := *r.opts.Dialer
		if len(d.Subprotocols) == 0 {
			d.Subprotocols = []string{defaultChatieSubprotocol}
		}
		if d.HandshakeTimeout <= 0 {
			d.HandshakeTimeout = 15 * time.Second
		}
		return &d
	}
	return &websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 15 * time.Second,
		Subprotocols:     []string{defaultChatieSubprotocol},
	}
}

func (r *ChatieDiscoveryReporter) run(ctx context.Context, ep DiscoveryEndpoint, done chan struct{}) {
	defer close(done)
	defer r.notifyState("stopped", nil)

	backoff := r.opts.ReconnectMin
	for {
		if ctx.Err() != nil {
			return
		}
		connStart := time.Now()
		err := r.serveOnce(ctx, ep)
		if ctx.Err() != nil {
			return
		}
		r.notifyState("disconnected", err)
		if err != nil {
			r.logf("service: chatie discovery disconnected: %v", err)
		}
		if time.Since(connStart) > r.opts.HeartbeatInterval {
			backoff = r.opts.ReconnectMin
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > r.opts.ReconnectMax {
			backoff = r.opts.ReconnectMax
		}
	}
}

func (r *ChatieDiscoveryReporter) serveOnce(ctx context.Context, ep DiscoveryEndpoint) error {
	header := http.Header{
		"Authorization": []string{"Token " + ep.Token},
	}
	conn, resp, err := r.dialer().DialContext(ctx, r.opts.URL, header)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	r.notifyState("connected", nil)

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()

	var writeMu sync.Mutex
	writeJSON := func(v interface{}) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(defaultDiscoveryWriteWait))
		return conn.WriteJSON(v)
	}
	writeClose := func() {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	}

	readErrCh := make(chan error, 1)
	go func() {
		defer close(readErrCh)
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				readErrCh <- err
				return
			}
			if reply, ok := handleChatieMessage(raw, ep); ok {
				if writeErr := writeJSON(reply); writeErr != nil {
					readErrCh <- writeErr
					return
				}
			}
		}
	}()

	heartbeat := time.NewTicker(r.opts.HeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-connCtx.Done():
			writeClose()
			_ = conn.Close()
			<-readErrCh
			return connCtx.Err()
		case err := <-readErrCh:
			return err
		case <-heartbeat.C:
			frame := chatieIOEvent{
				Name:    "heartbeat",
				Payload: json.RawMessage(`"wechaty-puppet-linux"`),
			}
			if err := writeJSON(frame); err != nil {
				return err
			}
		}
	}
}

func handleChatieMessage(raw []byte, ep DiscoveryEndpoint) (interface{}, bool) {
	var ev chatieIOEvent
	if err := json.Unmarshal(raw, &ev); err != nil {
		return nil, false
	}
	switch ev.Name {
	case "jsonrpc":
		var req chatieJSONRPCRequest
		if err := json.Unmarshal(ev.Payload, &req); err != nil || req.Method == "" {
			return nil, false
		}
		resp := dispatchChatieRPC(req, ep)
		payload, err := json.Marshal(resp)
		if err != nil {
			return nil, false
		}
		return chatieIOEvent{
			Name:    "jsonrpc",
			Payload: payload,
		}, true
	case "ding":
		return chatieIOEvent{
			Name:    "dong",
			Payload: ev.Payload,
		}, true
	default:
		return nil, false
	}
}

func dispatchChatieRPC(req chatieJSONRPCRequest, ep DiscoveryEndpoint) chatieJSONRPCResponse {
	resp := chatieJSONRPCResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}
	switch req.Method {
	case "hostieGrpcPort", "getHostieGrpcPort", "grpcPort", "getGrpcPort":
		resp.Result = ep.Port
	case "hostieEndpoint", "getHostieEndpoint":
		resp.Result = fmt.Sprintf("%s:%d", ep.Host, ep.Port)
	case "ding":
		resp.Result = "dong"
	case "ping":
		resp.Result = "pong"
	default:
		resp.Error = &chatieJSONRPCError{
			Code:    -32601,
			Message: "method not found: " + req.Method,
		}
	}
	return resp
}

// HTTPDiscoveryOptions configures HTTPDiscoveryReporter.
type HTTPDiscoveryOptions struct {
	// RegisterURL receives an HTTP POST/PUT (configured by Method) with DiscoveryEndpoint JSON on Start.
	RegisterURL string
	// HeartbeatURL receives periodic HTTP updates with DiscoveryEndpoint JSON (defaults to RegisterURL).
	HeartbeatURL string
	// DeregisterURL optionally receives an HTTP DELETE (or POST) notification on Stop.
	DeregisterURL string
	// Method overrides the HTTP method for RegisterURL/HeartbeatURL (default POST).
	Method string
	// HeartbeatInterval sets how often HeartbeatURL is pinged (default 30s).
	HeartbeatInterval time.Duration
	// Headers are attached to every HTTP request.
	Headers http.Header
	// Client optionally overrides the HTTP client (default 10s timeout).
	Client *http.Client
	// Logger receives non-fatal errors.
	Logger Logger
	// OnError optionally observes register/heartbeat/deregister request failures.
	OnError func(error)
}

// HTTPDiscoveryReporter pushes service registration and periodic heartbeats to
// a custom HTTP service discovery endpoint.
type HTTPDiscoveryReporter struct {
	opts HTTPDiscoveryOptions

	mu     sync.Mutex
	ep     DiscoveryEndpoint
	cancel context.CancelFunc
	done   chan struct{}
}

// NewHTTPDiscoveryReporter constructs an HTTP-based discovery reporter.
func NewHTTPDiscoveryReporter(opts HTTPDiscoveryOptions) *HTTPDiscoveryReporter {
	if opts.HeartbeatURL == "" {
		opts.HeartbeatURL = opts.RegisterURL
	}
	if opts.Method == "" {
		opts.Method = http.MethodPost
	}
	if opts.HeartbeatInterval <= 0 {
		opts.HeartbeatInterval = defaultDiscoveryHeartbeat
	}
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: defaultDiscoveryHTTPTimeout}
	}
	return &HTTPDiscoveryReporter{opts: opts}
}

// Start posts initial endpoint registration synchronously and begins periodic heartbeats.
func (r *HTTPDiscoveryReporter) Start(ctx context.Context, ep DiscoveryEndpoint) error {
	if r.opts.RegisterURL == "" {
		return errors.New("service: HTTPDiscoveryOptions.RegisterURL is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := r.postJSON(ctx, r.opts.Method, r.opts.RegisterURL, ep); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancel != nil {
		return errors.New("service: HTTPDiscoveryReporter already started")
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	r.ep = ep
	r.cancel = cancel
	r.done = done

	go r.heartbeatLoop(loopCtx, ep, done)
	return nil
}

// Stop stops the heartbeat loop and optionally notifies DeregisterURL.
func (r *HTTPDiscoveryReporter) Stop(ctx context.Context) error {
	r.mu.Lock()
	cancel := r.cancel
	done := r.done
	ep := r.ep
	r.cancel = nil
	r.done = nil
	r.mu.Unlock()

	if cancel != nil {
		cancel()
		if ctx == nil {
			ctx = context.Background()
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if r.opts.DeregisterURL != "" {
		if ctx == nil {
			ctx = context.Background()
		}
		return r.postJSON(ctx, http.MethodPost, r.opts.DeregisterURL, ep)
	}
	return nil
}

func (r *HTTPDiscoveryReporter) heartbeatLoop(ctx context.Context, ep DiscoveryEndpoint, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(r.opts.HeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reqCtx, cancel := context.WithTimeout(ctx, defaultDiscoveryHTTPTimeout)
			err := r.postJSON(reqCtx, r.opts.Method, r.opts.HeartbeatURL, ep)
			cancel()
			if err != nil {
				if r.opts.OnError != nil {
					r.opts.OnError(err)
				}
				if r.opts.Logger != nil {
					r.opts.Logger.Printf("service: http discovery heartbeat failed: %v", err)
				}
			}
		}
	}
}

func (r *HTTPDiscoveryReporter) postJSON(ctx context.Context, method, targetURL string, payload interface{}) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	for k, vals := range r.opts.Headers {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Content-Type", "application/json")
	if ep, ok := payload.(DiscoveryEndpoint); ok && ep.Token != "" && req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+ep.Token)
	}

	resp, err := r.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("service: discovery endpoint %s returned HTTP %d", targetURL, resp.StatusCode)
	}
	return nil
}
