// Command builtin-bot demonstrates embedding go-wechaty-puppet-linux directly
// inside a go-wechaty bot process without an external gRPC gateway.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mdp/qrterminal/v3"
	"github.com/wechaty/go-wechaty/wechaty"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	"github.com/wechaty/go-wechaty/wechaty/user"

	puppetlinux "github.com/wechaty/go-wechaty-puppet-linux"
)

func renderTerminalQR(qr string) string {
	if strings.TrimSpace(qr) == "" {
		return ""
	}
	var b bytes.Buffer
	qrterminal.Generate(qr, qrterminal.L, &b)
	return strings.TrimRight(b.String(), "\n")
}

func formatScanMessage(qr string, status schemas.ScanStatus, data string) string {
	const dataURIPrefix = "data:image/png;base64,"
	if strings.HasPrefix(qr, dataURIPrefix) {
		return fmt.Sprintf("Scan [%s] (PNG data URI, %d bytes): %s", status, len(qr), data)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Scan [%s]: https://wechaty.js.org/qrcode/%s (%s)", status, url.QueryEscape(qr), data)
	if status == schemas.ScanStatusWaiting {
		if art := renderTerminalQR(qr); art != "" {
			b.WriteByte('\n')
			b.WriteString(art)
		}
	}
	return b.String()
}

func saveQRCodePNG(path string, png []byte) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("empty QR code path")
	}
	if len(png) == 0 {
		return errors.New("empty QR code PNG")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".login-qrcode-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(png); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func replyForText(text string) (string, bool) {
	if strings.TrimSpace(strings.ToLower(text)) == "ding" {
		return "dong", true
	}
	return "", false
}

func shouldReplySelf(msg *user.Message) bool {
	if msg == nil || !msg.Self() || msg.Room() != nil {
		return false
	}
	listener := msg.Listener()
	if listener == nil {
		return false
	}
	if listener.ID() == "filehelper" {
		return true
	}
	talker := msg.Talker()
	if talker != nil && listener.ID() == talker.ID() {
		return true
	}
	return false
}

func formatInitProgress(ev puppetlinux.InitProgressEvent) string {
	if ev.Err != nil {
		return fmt.Sprintf("init [%s]: %s (%v)", ev.Stage, ev.Message, ev.Err)
	}
	if ev.Done {
		if ev.Stage == "ready" {
			return fmt.Sprintf("init [ready]: %s", ev.Message)
		}
		return fmt.Sprintf("init [%s]: done - %s", ev.Stage, ev.Message)
	}
	return fmt.Sprintf("init [%s]: %s...", ev.Stage, ev.Message)
}

func handleIncomingMessage(msg *user.Message) {
	if msg == nil {
		return
	}
	reply, ok := replyForText(msg.Text())
	if !ok {
		return
	}
	if msg.Self() {
		if !shouldReplySelf(msg) {
			return
		}
		if _, err := msg.Listener().Say(reply); err != nil {
			log.Printf("reply failed: %v", err)
		}
		return
	}
	if _, err := msg.Say(reply); err != nil {
		log.Printf("reply failed: %v", err)
	}
}

func main() {
	stateDir := os.Getenv("WECHATY_LINUX_STATE_DIR")
	if stateDir == "" {
		stateDir = ".wechaty-linux-state"
	}
	qrFile := strings.TrimSpace(os.Getenv("WECHATY_QR_FILE"))

	opts := puppetlinux.Options{
		StateDir:            stateDir,
		ComputerName:        strings.TrimSpace(os.Getenv("WECHATY_LINUX_COMPUTER_NAME")),
		DeviceType:          strings.TrimSpace(os.Getenv("WECHATY_LINUX_DEVICE_TYPE")),
		DisableLoginTimeout: true,
		OnRecoveryEvent: func(ev puppetlinux.RecoveryEvent) {
			if ev.Err != nil {
				log.Printf("recovery [%s]: %s (%v)", ev.Stage, ev.Message, ev.Err)
				return
			}
			log.Printf("recovery [%s]: %s", ev.Stage, ev.Message)
		},
		OnInitProgress: func(ev puppetlinux.InitProgressEvent) {
			log.Println(formatInitProgress(ev))
		},
	}
	if qrFile != "" {
		opts.OnQRCode = func(png []byte) {
			if len(png) == 0 {
				return
			}
			if err := saveQRCodePNG(qrFile, png); err != nil {
				log.Printf("warning: save login QR PNG to %s failed: %v", qrFile, err)
			}
		}
	}

	puppet, err := puppetlinux.NewPuppetLinux(opts)
	if err != nil {
		log.Fatalf("create PuppetLinux: %v", err)
	}
	defer func() { _ = puppet.Close() }()

	bot := wechaty.NewWechaty(wechaty.WithPuppet(puppet))
	bot.OnScan(func(_ *wechaty.Context, qr string, status schemas.ScanStatus, data string) {
		log.Println(formatScanMessage(qr, status, data))
	})
	bot.OnLogin(func(_ *wechaty.Context, self *user.ContactSelf) {
		log.Printf("Logged in: %s (%s)", self.Name(), self.ID())
	})
	bot.OnLogout(func(_ *wechaty.Context, self *user.ContactSelf, reason string) {
		log.Printf("Logged out: %s (%s)", self.ID(), reason)
	})
	bot.OnError(func(_ *wechaty.Context, err error) {
		log.Printf("Puppet error: %v", err)
	})
	bot.OnMessage(func(_ *wechaty.Context, msg *user.Message) {
		handleIncomingMessage(msg)
	})

	if err := bot.Start(); err != nil {
		log.Fatalf("start Wechaty bot: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("Shutting down...")
	puppet.Stop()
}
