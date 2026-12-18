package main

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/mdp/qrterminal/v3"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
)

func TestFormatScanOutput(t *testing.T) {
	const rawURL = "http://weixin.qq.com/x/4Z1234567890abcdef12"
	urlMsg := formatScanOutput(rawURL, schemas.ScanStatusWaiting, "waiting")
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

	uriMsg := formatScanOutput("data:image/png;base64,AAAA", schemas.ScanStatusWaiting, "fallback")
	if !strings.Contains(uriMsg, "PNG data URI") {
		t.Fatalf("unexpected data-URI scan output: %q", uriMsg)
	}
	if strings.Count(uriMsg, "\n") != 0 {
		t.Fatalf("expected no terminal QR art for PNG data URI, got %q", uriMsg)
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
