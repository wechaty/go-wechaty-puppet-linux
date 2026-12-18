// Command service-client connects a standard go-wechaty bot to a remote
// wechaty-puppet-linux service over gRPC via wechaty-puppet-service.
package main

import (
	"bytes"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/mdp/qrterminal/v3"
	"github.com/wechaty/go-wechaty/wechaty"
	wechatyPuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	puppetservice "github.com/wechaty/go-wechaty/wechaty-puppet-service"
	"github.com/wechaty/go-wechaty/wechaty/user"
)

func renderTerminalQR(qr string) string {
	if strings.TrimSpace(qr) == "" {
		return ""
	}
	var b bytes.Buffer
	qrterminal.Generate(qr, qrterminal.L, &b)
	return strings.TrimRight(b.String(), "\n")
}

func formatScanOutput(qr string, status schemas.ScanStatus, data string) string {
	if strings.HasPrefix(qr, "data:image/png;base64,") {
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
	return talker != nil && listener.ID() == talker.ID()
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
	token := strings.TrimSpace(os.Getenv("WECHATY_PUPPET_SERVICE_TOKEN"))
	if token == "" {
		log.Fatal("WECHATY_PUPPET_SERVICE_TOKEN is required (e.g. insecure_my-token)")
	}
	endpoint := strings.TrimSpace(os.Getenv("WECHATY_PUPPET_SERVICE_ENDPOINT"))

	puppet, err := puppetservice.NewNewPuppetService(puppetservice.Options{
		Option: wechatyPuppet.Option{
			Token:    token,
			Endpoint: endpoint, // when empty, resolves via Chatie api.chatie.io using token
		},
	})
	if err != nil {
		log.Fatalf("create PuppetService: %v", err)
	}

	bot := wechaty.NewWechaty(wechaty.WithPuppet(puppet))
	bot.OnScan(func(_ *wechaty.Context, qr string, status schemas.ScanStatus, data string) {
		log.Println(formatScanOutput(qr, status, data))
	})
	bot.OnLogin(func(_ *wechaty.Context, self *user.ContactSelf) {
		log.Printf("Logged in remotely as %s (%s)", self.Name(), self.ID())
	})
	bot.OnReady(func(_ *wechaty.Context) {
		log.Println("Remote puppet ready; listening for messages")
	})
	bot.OnLogout(func(_ *wechaty.Context, self *user.ContactSelf, reason string) {
		log.Printf("Logged out remotely: %s (%s)", self.ID(), reason)
	})
	bot.OnError(func(_ *wechaty.Context, err error) {
		log.Printf("Puppet error: %v", err)
	})
	bot.OnMessage(func(_ *wechaty.Context, msg *user.Message) {
		handleIncomingMessage(msg)
	})

	if err := bot.Start(); err != nil {
		log.Fatalf("start remote bot: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	log.Println("Stopping remote client...")
	puppet.Stop()
}
