package client

import (
	"errors"
	"strings"
	"testing"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/driver"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pb"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/protocol/pbwire"
	"google.golang.org/protobuf/proto"
)

func TestDefaultDeviceTypeForArch(t *testing.T) {
	cases := []struct {
		goarch string
		want   string
	}{
		{goarch: "amd64", want: "UnifiedPCLinux x86_64"},
		{goarch: "arm64", want: "UnifiedPCLinux aarch64"},
		{goarch: "ARM64", want: "UnifiedPCLinux aarch64"},
		{goarch: "loong64", want: "UnifiedPCLinux loongarch64"},
		{goarch: "386", want: "UnifiedPCLinux x86_64"},
		{goarch: "riscv64", want: "UnifiedPCLinux x86_64"},
		{goarch: "", want: "UnifiedPCLinux x86_64"},
	}
	for _, tc := range cases {
		if got := defaultDeviceTypeForArch(tc.goarch); got != tc.want {
			t.Fatalf("defaultDeviceTypeForArch(%q) = %q, want %q", tc.goarch, got, tc.want)
		}
	}
	wantRuntime := defaultDeviceTypeForArch(strings.TrimSpace(""))
	if got := DefaultDeviceType(); got == "" || !strings.HasPrefix(got, "UnifiedPCLinux ") {
		t.Fatalf("DefaultDeviceType() = %q (fallback %q)", got, wantRuntime)
	}
}

func TestNewQRLoginDefaultDeviceType(t *testing.T) {
	loginClient, err := NewLoginClient(ClientOptions{})
	if err != nil {
		t.Fatalf("NewLoginClient: %v", err)
	}
	wantDefault := DefaultDeviceType()

	for _, raw := range []string{"", "   "} {
		qrLogin, err := NewQRLogin(loginClient, raw, AccountOptions{})
		if err != nil {
			t.Fatalf("NewQRLogin(%q): %v", raw, err)
		}
		if qrLogin.deviceType != wantDefault {
			t.Fatalf("NewQRLogin(%q).deviceType = %q, want %q", raw, qrLogin.deviceType, wantDefault)
		}
	}

	custom, err := NewQRLogin(loginClient, "UnifiedPCLinux aarch64", AccountOptions{})
	if err != nil {
		t.Fatalf("NewQRLogin(custom): %v", err)
	}
	if custom.deviceType != "UnifiedPCLinux aarch64" {
		t.Fatalf("custom.deviceType = %q, want %q", custom.deviceType, "UnifiedPCLinux aarch64")
	}
}

func TestDriverLoginStatusMapping(t *testing.T) {
	cases := map[LoginStatus]driver.LoginStatus{
		LoginPending:   driver.LoginPending,
		LoginScanned:   driver.LoginScanned,
		LoginApproved:  driver.LoginApproved,
		LoginExpired:   driver.LoginExpired,
		LoginCancelled: driver.LoginCancelled,
		LoginRejected:  driver.LoginRejected,
		LoginCompleted: driver.LoginCompleted,
	}
	for in, want := range cases {
		if got := mapLoginStatus(in); got != want {
			t.Fatalf("mapLoginStatus(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestDriverErrorTranslation(t *testing.T) {
	if !errors.Is(translateDriverError(ErrAccountStopped), driver.ErrSessionStopped) {
		t.Fatal("expected ErrSessionStopped")
	}
	if !errors.Is(translateDriverError(ErrMediaUpload), driver.ErrMediaUpload) {
		t.Fatal("expected ErrMediaUpload")
	}
	var rejected *driver.ServiceRejected
	if !errors.As(translateDriverError(&ServiceRejected{Service: "send", Code: -433}), &rejected) || rejected.Code != -433 {
		t.Fatalf("unexpected rejected translation: %v", rejected)
	}
}

func TestDecodeSyncBatchCommands(t *testing.T) {
	// Command 5 (AddMsg): From=alice, To=self, Type=1, Content="hi", CreateTime=1700000000, NewMsgId=42
	addMsg, err := proto.Marshal(&pb.AddMsg{
		MsgId:        proto.Int32(7),
		FromUserName: pbwire.MakeSKString("wxid_alice"),
		ToUserName:   pbwire.MakeSKString("wxid_self"),
		MsgType:      proto.Int32(1),
		Content:      pbwire.MakeSKString("hi"),
		Status:       proto.Uint32(0),
		ImgStatus:    proto.Uint32(0),
		ImgBuf:       pbwire.MakeBuffer(nil),
		CreateTime:   proto.Uint32(1700000000),
		MsgSource:    []byte("<msgsource><atuserlist>wxid_self</atuserlist></msgsource>"),
		NewMsgId:     proto.Uint64(42),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Command 2 (ModContact)
	modContact, err := proto.Marshal(&pb.ModContact{
		UserName: pbwire.MakeSKString("wxid_bob"),
		NickName: pbwire.MakeSKString("Bob"),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Command 4 (DelContact)
	delContact, err := proto.Marshal(&pb.DelContact{
		UserName: pbwire.MakeSKString("wxid_gone"),
	})
	if err != nil {
		t.Fatal(err)
	}

	out := decodeSyncBatch(SyncBatch{
		Cursor:       []byte("c1"),
		Continuation: true,
		Commands: []SyncCommand{
			{ID: 5, Payload: addMsg},
			{ID: 2, Payload: modContact},
			{ID: 4, Payload: delContact},
			{ID: 5, Payload: []byte{0xff}}, // malformed -> warning, page stays valid
		},
	}, "wxid_self")

	if string(out.Cursor) != "c1" || !out.Continuation {
		t.Fatalf("cursor/continuation mismatch: %+v", out)
	}
	if len(out.Messages) != 1 || out.Messages[0].Peer != "wxid_alice" || out.Messages[0].DedupeKey != "server:wxid_alice:42" {
		t.Fatalf("messages = %+v", out.Messages)
	}
	if out.Messages[0].Source == "" {
		t.Fatal("expected MsgSource preserved")
	}
	if len(out.Contacts) != 1 || out.Contacts[0].Username != "wxid_bob" || out.Contacts[0].Nickname != "Bob" {
		t.Fatalf("contacts = %+v", out.Contacts)
	}
	if len(out.DeletedContacts) != 1 || out.DeletedContacts[0] != "wxid_gone" {
		t.Fatalf("deleted = %+v", out.DeletedContacts)
	}
	if len(out.Warnings) != 1 {
		t.Fatalf("warnings = %v", out.Warnings)
	}
}
