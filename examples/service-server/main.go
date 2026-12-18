// Command service-server hosts go-wechaty-puppet-linux as a remote Wechaty
// Puppet Service gRPC server with optional Chatie or HTTP discovery reporting.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mdp/qrterminal/v3"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"

	puppetlinux "github.com/wechaty/go-wechaty-puppet-linux"
	"github.com/wechaty/go-wechaty-puppet-linux/service"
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

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func buildDiscoveryReporter() service.DiscoveryReporter {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("WECHATY_DISCOVERY_MODE")))
	url := strings.TrimSpace(os.Getenv("WECHATY_DISCOVERY_URL"))

	switch mode {
	case "", "none":
		return nil
	case "chatie":
		return service.NewChatieDiscoveryReporter(service.ChatieDiscoveryOptions{
			URL:    url, // defaults to service.DefaultChatieDiscoveryURL when empty
			Logger: log.Default(),
		})
	case "http":
		if url == "" {
			log.Fatal("WECHATY_DISCOVERY_URL is required when WECHATY_DISCOVERY_MODE=http")
		}
		return service.NewHTTPDiscoveryReporter(service.HTTPDiscoveryOptions{
			RegisterURL:   url,
			DeregisterURL: strings.TrimSpace(os.Getenv("WECHATY_DISCOVERY_DEREGISTER_URL")),
			Logger:        log.Default(),
		})
	default:
		log.Fatalf("unsupported WECHATY_DISCOVERY_MODE=%q (expected none, chatie, or http)", mode)
		return nil
	}
}

func main() {
	token := strings.TrimSpace(os.Getenv("WECHATY_PUPPET_SERVICE_TOKEN"))
	if token == "" {
		log.Fatal("WECHATY_PUPPET_SERVICE_TOKEN is required (e.g. insecure_my-token for go-wechaty insecure mode)")
	}

	port := envOrDefault("WECHATY_PUPPET_SERVER_PORT", "8788")
	addr := ":" + port
	stateDir := envOrDefault("WECHATY_LINUX_STATE_DIR", ".wechaty-linux-service-state")
	qrFile := strings.TrimSpace(os.Getenv("WECHATY_QR_FILE"))

	var advertisePort int
	if raw := strings.TrimSpace(os.Getenv("WECHATY_ADVERTISE_PORT")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			log.Fatalf("invalid WECHATY_ADVERTISE_PORT %q: %v", raw, err)
		}
		advertisePort = parsed
	}

	var tlsCfg *service.TLSConfig
	certFile := strings.TrimSpace(os.Getenv("WECHATY_TLS_CERT_FILE"))
	keyFile := strings.TrimSpace(os.Getenv("WECHATY_TLS_KEY_FILE"))
	if certFile != "" || keyFile != "" {
		tlsCfg = &service.TLSConfig{
			CertFile: certFile,
			KeyFile:  keyFile,
		}
	}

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

	puppet.On(schemas.PuppetEventNameScan, func(args ...interface{}) {
		if len(args) == 0 {
			return
		}
		payload, ok := args[0].(*schemas.EventScanPayload)
		if !ok || payload == nil {
			return
		}
		log.Println(formatScanMessage(payload.QrCode, payload.Status, payload.Data))
	})

	srv, err := service.NewServer(service.Options{
		Puppet:        puppet,
		Token:         token,
		Address:       addr,
		AdvertiseHost: strings.TrimSpace(os.Getenv("WECHATY_ADVERTISE_HOST")),
		AdvertisePort: advertisePort,
		TLS:           tlsCfg,
		Discovery:     buildDiscoveryReporter(),
		Logger:        log.Default(),
	})
	if err != nil {
		log.Fatalf("create Puppet Service server: %v", err)
	}

	if err := srv.Start(context.Background()); err != nil {
		log.Fatalf("start Puppet Service server: %v", err)
	}
	log.Printf("Puppet Service listening on %s", srv.Addr())

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("Stopping Puppet Service server...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Stop(ctx); err != nil {
		log.Printf("shutdown warning: %v", err)
	}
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
