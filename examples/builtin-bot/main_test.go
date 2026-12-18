package main

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mdp/qrterminal/v3"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"

	puppetlinux "github.com/wechaty/go-wechaty-puppet-linux"
)

func TestFormatScanMessage(t *testing.T) {
	const rawURL = "http://weixin.qq.com/x/4Z1234567890abcdef12"
	urlMsg := formatScanMessage(rawURL, schemas.ScanStatusWaiting, "waiting")
	wantLink := "https://wechaty.js.org/qrcode/" + url.QueryEscape(rawURL)
	if !strings.Contains(urlMsg, wantLink) {
		t.Fatalf("expected escaped Wechaty link %q in %q", wantLink, urlMsg)
	}

	var wantQR bytes.Buffer
	qrterminal.Generate(rawURL, qrterminal.L, &wantQR)
	wantArt := strings.TrimRight(wantQR.String(), "\n")
	lines := strings.SplitN(urlMsg, "\n", 2)
	if len(lines) != 2 {
		t.Fatalf("expected 1 header line + QR art, got %d parts", len(lines))
	}
	if !strings.Contains(lines[1], "\x1b[40m") || !strings.Contains(lines[1], "\x1b[47m") {
		t.Fatalf("expected ANSI black-on-white blocks in %q", lines[1])
	}
	if lines[1] != wantArt {
		t.Fatalf("terminal QR output mismatch:\ngot:\n%s\nwant:\n%s", lines[1], wantArt)
	}
	if renderTerminalQR("") != "" {
		t.Fatal("expected empty string for empty QR payload")
	}

	uriMsg := formatScanMessage("data:image/png;base64,AAAA", schemas.ScanStatusWaiting, "fallback")
	if !strings.Contains(uriMsg, "PNG data URI") {
		t.Fatalf("unexpected data-URI scan message: %q", uriMsg)
	}
	if strings.Count(uriMsg, "\n") != 0 {
		t.Fatalf("expected no terminal QR art for PNG data URI, got %q", uriMsg)
	}
}

func TestSaveQRCodePNG(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "login-qrcode.png")
	want := []byte("\x89PNG\r\n\x1a\nfake-qr-bytes")
	if err := saveQRCodePNG(target, want); err != nil {
		t.Fatalf("saveQRCodePNG: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("saved bytes = %q, want %q", got, want)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("file permissions = %o, want 0600", perm)
	}
}

func TestReplyForText(t *testing.T) {
	if reply, ok := replyForText("  Ding "); !ok || reply != "dong" {
		t.Fatalf("replyForText(\"  Ding \") = (%q, %t), want (\"dong\", true)", reply, ok)
	}
	if reply, ok := replyForText("hello"); ok || reply != "" {
		t.Fatalf("replyForText(\"hello\") = (%q, %t), want (\"\", false)", reply, ok)
	}
	if shouldReplySelf(nil) {
		t.Fatal("shouldReplySelf(nil) = true, want false")
	}
}

func TestFormatInitProgress(t *testing.T) {
	cases := []struct {
		name string
		ev   puppetlinux.InitProgressEvent
		want string
	}{
		{
			name: "active",
			ev:   puppetlinux.InitProgressEvent{Stage: "bootstrap", Message: "syncing contacts and rooms"},
			want: "init [bootstrap]: syncing contacts and rooms...",
		},
		{
			name: "done stage",
			ev:   puppetlinux.InitProgressEvent{Stage: "replay", Message: "replayed 5 offline messages", Done: true},
			want: "init [replay]: done - replayed 5 offline messages",
		},
		{
			name: "ready",
			ev:   puppetlinux.InitProgressEvent{Stage: "ready", Message: "initialization complete; listening for real-time messages", Done: true},
			want: "init [ready]: initialization complete; listening for real-time messages",
		},
		{
			name: "error",
			ev:   puppetlinux.InitProgressEvent{Stage: "bootstrap", Message: "contact bootstrap failed", Done: true, Err: errors.New("timeout")},
			want: "init [bootstrap]: contact bootstrap failed (timeout)",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatInitProgress(tc.ev); got != tc.want {
				t.Fatalf("formatInitProgress() = %q, want %q", got, tc.want)
			}
		})
	}
}
