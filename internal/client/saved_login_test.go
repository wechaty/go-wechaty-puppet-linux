package client

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func testAutoAuthToken(t *testing.T) []byte {
	t.Helper()
	b, _ := proto.Marshal(&pb.AutoAuthKeyToken{
		Part1: pbwire.MakeBuffer(bytes.Repeat([]byte{0x51}, 32)),
		Part2: pbwire.MakeBuffer(bytes.Repeat([]byte{0x52}, 16)),
	})
	return b
}

func TestStartSavedDeviceLogin(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state := testAccountState(t)
	state.AutoAuthKey = testAutoAuthToken(t)
	state.KeyInfo = []byte("saved key info")
	fakeCookie := []byte{9}
	client.prelogin = func(_ context.Context, longHost, shortHost string, cgi uint16, path string, plain, cookie, authKey []byte, fixedVersion uint16) ([]byte, []byte, uint16, error) {
		if cgi != 654 || path != "/cgi-bin/micromsg-bin/pushloginurl" {
			t.Fatalf("route = %d %s", cgi, path)
		}
		if longHost != state.LongHost || shortHost != state.ShortHost {
			t.Fatalf("hosts = %s/%s", longHost, shortHost)
		}
		if !bytes.Equal(cookie, state.Cookie) || len(authKey) != 0 || fixedVersion != 0 {
			t.Fatalf("cookie/auth/version = %x/%x/%d", cookie, authKey, fixedVersion)
		}
		var req pb.PushLoginURLRequest
		if err := pbwire.UnmarshalBounded(plain, 0, &req); err != nil {
			t.Fatal(err)
		}
		if string(req.GetUsername()) != state.OwnUsername {
			t.Fatalf("username = %q", req.GetUsername())
		}
		token, err := pbwire.Unbuffer(req.GetAutoAuthKey())
		if err != nil || !bytes.Equal(token, state.AutoAuthKey) {
			t.Fatalf("token mismatch: %v", err)
		}
		publicKey, err := pbwire.Unbuffer(req.GetPubKey())
		if err != nil || !strings.HasPrefix(string(publicKey), "-----BEGIN PUBLIC KEY-----") {
			t.Fatalf("public key = %q, %v", publicKey, err)
		}
		identifier := bytes.Repeat([]byte{0x61}, 20)
		notifyKey := bytes.Repeat([]byte{0x62}, 16)
		reply, _ := proto.Marshal(&pb.PushLoginURLResponse{
			BaseResponse: &pb.BaseResponse{Ret: proto.Int32(0)},
			Uuid:         identifier,
			NotifyKey:    pbwire.MakeBuffer(notifyKey),
		})
		return reply, fakeCookie, 10014, nil
	}
	attempt, err := client.StartSavedDeviceLogin(context.Background(), state, "go-wechaty")
	if err != nil {
		t.Fatal(err)
	}
	if len(attempt.QRPNG) != 0 || len(attempt.Identifier) != 20 || len(attempt.NotifyKey) != 16 {
		t.Fatalf("attempt = %+v", attempt)
	}
	if !bytes.Equal(attempt.Cookie, fakeCookie) || !bytes.Equal(attempt.KeyInfo, state.KeyInfo) ||
		attempt.ComputerName != "go-wechaty" || attempt.Status != LoginPending {
		t.Fatalf("attempt fields = %+v", attempt)
	}
	if err := attempt.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestStartSavedDeviceLoginRejected(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state := testAccountState(t)
	state.AutoAuthKey = testAutoAuthToken(t)
	client.prelogin = func(context.Context, string, string, uint16, string, []byte, []byte, []byte, uint16) ([]byte, []byte, uint16, error) {
		b, _ := proto.Marshal(&pb.PushLoginURLResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(8)}})
		return b, nil, 0, nil
	}
	_, err = client.StartSavedDeviceLogin(context.Background(), state, "go-wechaty")
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Service != "saved_device_login" || rejected.Code != 8 {
		t.Fatalf("error = %v", err)
	}
}

func TestStartSavedDeviceLoginRequiresToken(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.StartSavedDeviceLogin(context.Background(), testAccountState(t), "go-wechaty"); err == nil {
		t.Fatal("missing auto-auth token accepted")
	}
}

func decodeAutoAuthPoint(t *testing.T, plain []byte) []byte {
	t.Helper()
	var req pb.AutoAuthRequest
	if err := pbwire.UnmarshalBounded(plain, 0, &req); err != nil {
		t.Fatal(err)
	}
	point, err := pbwire.Unbuffer(req.GetRsaReqData().GetCliPubEcdhKey().GetKey())
	if err != nil {
		t.Fatal(err)
	}
	return point
}

func TestRenewSession(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state := testAccountState(t)
	state.AutoAuthKey = testAutoAuthToken(t)
	state.KeyInfo = []byte("saved key info")
	oldSession := append([]byte(nil), state.SessionKey...)
	var wantSession, wantRequest, wantResponse []byte
	client.prelogin = func(_ context.Context, longHost, shortHost string, cgi uint16, path string, plain, cookie, authKey []byte, fixedVersion uint16) ([]byte, []byte, uint16, error) {
		if cgi != 763 || path != "/cgi-bin/micromsg-bin/secautoauth" {
			t.Fatalf("route = %d %s", cgi, path)
		}
		if longHost != state.LongHost || shortHost != state.ShortHost {
			t.Fatalf("hosts = %s/%s", longHost, shortHost)
		}
		if !bytes.Equal(cookie, state.Cookie) || !bytes.Equal(authKey, state.AutoAuthKey) || fixedVersion != 0 {
			t.Fatalf("cookie/auth/version = %x/%x/%d", cookie, authKey, fixedVersion)
		}
		point := decodeAutoAuthPoint(t, plain)
		response, session, request, responseKey := authResponse(t, point)
		wantSession, wantRequest, wantResponse = session, request, responseKey
		return response, []byte{7, 7}, 10014, nil
	}
	next, err := client.RenewSession(context.Background(), state, "go-wechaty")
	if err != nil {
		t.Fatal(err)
	}
	if next.OwnUsername != state.OwnUsername || next.UIN != state.UIN {
		t.Fatalf("identity changed: %+v", next)
	}
	if !bytes.Equal(next.SessionKey, wantSession) || !bytes.Equal(next.RequestKey, wantRequest) || !bytes.Equal(next.ResponseKey, wantResponse) {
		t.Fatal("session keys not refreshed")
	}
	if !bytes.Equal(next.Cookie, []byte{7, 7}) || next.LongHost != state.LongHost || next.ShortHost != state.ShortHost {
		t.Fatalf("routing fields = %+v", next)
	}
	if next.AuthSnapshot.UpdateMask != 1 || len(next.AuthSnapshot.Response) == 0 {
		t.Fatalf("auth snapshot = %+v", next.AuthSnapshot)
	}
	if !bytes.Equal(state.SessionKey, oldSession) {
		t.Fatal("input state mutated")
	}
}

func TestRenewSessionRejected(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	state := testAccountState(t)
	state.AutoAuthKey = testAutoAuthToken(t)
	client.prelogin = func(context.Context, string, string, uint16, string, []byte, []byte, []byte, uint16) ([]byte, []byte, uint16, error) {
		b, _ := proto.Marshal(&pb.UnifyAuthResponse{BaseResponse: &pb.BaseResponse{Ret: proto.Int32(9)}})
		return b, nil, 0, nil
	}
	_, err = client.RenewSession(context.Background(), state, "go-wechaty")
	var rejected *ServiceRejected
	if !errors.As(err, &rejected) || rejected.Service != "automatic_authentication" || rejected.Code != 9 {
		t.Fatalf("error = %v", err)
	}
}

func TestRenewSessionRequiresToken(t *testing.T) {
	client, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.RenewSession(context.Background(), testAccountState(t), "go-wechaty"); err == nil {
		t.Fatal("missing auto-auth token accepted")
	}
}
