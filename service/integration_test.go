package service

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/wechaty/go-wechaty/wechaty"
	wechatyPuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/filebox"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	puppetservice "github.com/wechaty/go-wechaty/wechaty-puppet-service"
	"github.com/wechaty/go-wechaty/wechaty/user"
)

func TestWechatyPuppetServiceEndToEnd(t *testing.T) {
	puppet := newStubPuppet(t)
	puppet.contacts["wxid_bot"] = &schemas.ContactPayload{
		Id:     "wxid_bot",
		Name:   "Linux Bot",
		Friend: true,
	}
	puppet.contacts["wxid_alice"] = &schemas.ContactPayload{
		Id:     "wxid_alice",
		Name:   "Alice",
		Friend: true,
	}
	puppet.rooms["12345@chatroom"] = &schemas.RoomPayload{
		Id:           "12345@chatroom",
		Topic:        "Go Wechaty",
		MemberIdList: []string{"wxid_bot", "wxid_alice"},
	}
	puppet.messages["msg-in-1"] = &schemas.MessagePayload{
		MessagePayloadBase: schemas.MessagePayloadBase{
			Id:   "msg-in-1",
			Text: "ping from alice",
			Type: schemas.MessageTypeText,
		},
		MessagePayloadRoom: schemas.MessagePayloadRoom{
			TalkerId:   "wxid_alice",
			ListenerId: "wxid_bot",
		},
	}
	puppet.messages["msg-file-1"] = &schemas.MessagePayload{
		MessagePayloadBase: schemas.MessagePayloadBase{
			Id:       "msg-file-1",
			FileName: "hello.txt",
			Type:     schemas.MessageTypeAttachment,
		},
		MessagePayloadRoom: schemas.MessagePayloadRoom{
			TalkerId:   "wxid_alice",
			ListenerId: "wxid_bot",
		},
	}
	puppet.fileData["msg-file-1"] = []byte("hello-file-content")
	puppet.tags["wxid_alice"] = []string{"vip"}

	const token = "insecure_integration-token"
	srv := startTestServer(t, Options{
		Puppet: puppet,
		Token:  token,
	})

	remotePuppet, err := puppetservice.NewNewPuppetService(puppetservice.Options{
		Option: wechatyPuppet.Option{
			Token:    token,
			Endpoint: srv.Addr().String(),
		},
	})
	if err != nil {
		t.Fatalf("NewNewPuppetService: %v", err)
	}
	bot := wechaty.NewWechaty(wechaty.WithPuppet(remotePuppet))

	scanCh := make(chan string, 4)
	loginCh := make(chan string, 1)
	dongCh := make(chan string, 1)
	msgCh := make(chan string, 4)

	bot.OnScan(func(_ *wechaty.Context, qrCode string, status schemas.ScanStatus, _ string) {
		if status == schemas.ScanStatusWaiting {
			scanCh <- qrCode
		}
	})
	bot.OnLogin(func(_ *wechaty.Context, contact *user.ContactSelf) {
		loginCh <- contact.ID()
	})
	bot.OnDong(func(_ *wechaty.Context, data string) {
		dongCh <- data
	})
	bot.OnMessage(func(_ *wechaty.Context, msg *user.Message) {
		msgCh <- msg.ID() + ":" + msg.Text()
	})

	if err := bot.Start(); err != nil {
		t.Fatalf("bot.Start: %v", err)
	}
	// Note: go-wechaty v0.4.15's PuppetService.Stop() writes p.eventStream = nil
	// without synchronization while its startGrpcStream goroutine calls Recv().
	// Stopping the server cleanly closes the Event stream with EOF instead.
	t.Cleanup(func() {
		_ = srv.Stop(context.Background())
	})

	// 1. Scan event arrives on go-wechaty client.
	puppet.Emit(schemas.PuppetEventNameScan, &schemas.EventScanPayload{
		Status: schemas.ScanStatusWaiting,
		QrCode: "https://login.weixin.qq.com/l/e2e",
	})
	select {
	case gotQR := <-scanCh:
		if gotQR != "https://login.weixin.qq.com/l/e2e" {
			t.Fatalf("scan QR = %q", gotQR)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Scan")
	}

	// 2. Login event arrives and populates client SelfID.
	puppet.setSelfID("wxid_bot")
	puppet.Emit(schemas.PuppetEventNameLogin, &schemas.EventLoginPayload{ContactId: "wxid_bot"})
	puppet.Emit(schemas.PuppetEventNameReady, &schemas.EventReadyPayload{})
	select {
	case gotLogin := <-loginCh:
		if gotLogin != "wxid_bot" {
			t.Fatalf("login contact = %q", gotLogin)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Login")
	}

	// 3. Ding -> Dong over Event stream.
	remotePuppet.Ding("ping-e2e")
	select {
	case gotDong := <-dongCh:
		if gotDong != "ping-e2e" {
			t.Fatalf("dong = %q", gotDong)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Dong")
	}

	// 4. Incoming Message + MessageRawPayload + MessageSendText.
	puppet.Emit(schemas.PuppetEventNameMessage, &schemas.EventMessagePayload{MessageId: "msg-in-1"})
	select {
	case gotMsg := <-msgCh:
		if gotMsg != "msg-in-1:ping from alice" {
			t.Fatalf("message = %q", gotMsg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Message")
	}

	msgID, err := remotePuppet.MessageSendText("wxid_alice", "pong from remote")
	if err != nil || msgID != "sent-text-1" {
		t.Fatalf("MessageSendText = %q, %v", msgID, err)
	}
	puppet.mu.Lock()
	gotText := puppet.lastSentText
	puppet.mu.Unlock()
	if gotText != "wxid_alice:pong from remote" {
		t.Fatalf("puppet received text = %q", gotText)
	}

	// 5. File retrieval (MessageFileStream + MessageImage) and MessageSendFile.
	fb, err := remotePuppet.MessageFile("msg-file-1")
	if err != nil {
		t.Fatalf("MessageFile: %v", err)
	}
	fileBytes, err := fb.ToBytes()
	if err != nil || string(fileBytes) != "hello-file-content" {
		t.Fatalf("MessageFile bytes = %q, %v", fileBytes, err)
	}

	imgBox, err := remotePuppet.MessageImage("msg-file-1", schemas.ImageTypeHD)
	if err != nil {
		t.Fatalf("MessageImage: %v", err)
	}
	imgBytes, err := imgBox.ToBytes()
	if err != nil || string(imgBytes) != "hello-file-content" {
		t.Fatalf("MessageImage bytes = %q, %v", imgBytes, err)
	}

	outBox := filebox.FromBase64("d29ybGQ=", filebox.WithName("world.txt"))
	sentFileID, err := remotePuppet.MessageSendFile("wxid_alice", outBox)
	if err != nil || sentFileID != "sent-file-1" {
		t.Fatalf("MessageSendFile = %q, %v", sentFileID, err)
	}
	puppet.mu.Lock()
	sentData := append([]byte(nil), puppet.lastSentFile...)
	sentName := puppet.lastSentName
	puppet.mu.Unlock()
	if !bytes.Equal(sentData, []byte("world")) || sentName != "world.txt" {
		t.Fatalf("sent file = %q (%q)", sentData, sentName)
	}

	// 6. ContactList, RoomList, TagContactList.
	cids, err := remotePuppet.ContactList()
	if err != nil || len(cids) != 2 {
		t.Fatalf("ContactList = %v, %v", cids, err)
	}
	rids, err := remotePuppet.RoomList()
	if err != nil || len(rids) != 1 || rids[0] != "12345@chatroom" {
		t.Fatalf("RoomList = %v, %v", rids, err)
	}
	tags, err := remotePuppet.TagContactList("wxid_alice")
	if err != nil || len(tags) != 1 || tags[0] != "vip" {
		t.Fatalf("TagContactList = %v, %v", tags, err)
	}
	_ = strings.TrimSpace("")
}
