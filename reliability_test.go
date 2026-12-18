package puppetlinux

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/client"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/driver"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/storage/credential"
)

func TestImmediateStopAndClose(t *testing.T) {
	p, err := newWithDriver(Options{DisableSync: true}, driverConfig{login: &blockingLogin{started: make(chan struct{})}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		p.Stop()
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Start(); err == nil {
		t.Fatal("closed puppet restarted")
	}
}

func TestCustomStoreCursorAndRestart(t *testing.T) {
	ctx := context.Background()
	opt := Options{Store: NewMemoryStore(), KeyProvider: StaticKeyProvider(make([]byte, 32)), DisableSync: true}
	cs, err := credential.OpenStore(opt.Store, opt.KeyProvider)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if err := cs.Save(ctx, validTestAccountState(t)); err != nil {
		t.Fatal(err)
	}
	p, err := newPuppetLinuxWithContext(ctx, opt, driverConfig{recoverSession: func(c context.Context, _ *client.LoginClient, _ *credential.Store, st *client.AccountState, o client.AccountOptions, _ string, _ func(credential.RecoveryEvent)) (driver.AccountSession, string, error) {
		defer st.Zero()
		s, e := client.NewSession(st, o)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.SaveSyncCursor(c, []byte("saved")); e != nil {
			t.Fatal(e)
		}
		got, e := s.LoadSyncCursor(c)
		if e != nil || !bytes.Equal(got, []byte("saved")) {
			t.Fatalf("cursor: %q %v", got, e)
		}
		return s, "session", nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = p.Close() }()
	for i := 0; i < 2; i++ {
		if err := p.Start(); err != nil {
			t.Fatal(err)
		}
		if p.SelfID() == "" {
			t.Fatal("account missing")
		}
		p.Stop()
	}
}

func TestReadyAndCommitOrdering(t *testing.T) {
	r := &fakeRuntime{cursor: []byte{1}, saveStarted: make(chan struct{}), syncBatches: []driver.SyncBatch{
		{Cursor: []byte{2}, Continuation: true, Messages: []driver.SyncMessage{{Peer: "alice", Type: 1, Text: syncString("a")}}},
		{Cursor: []byte{3}, Messages: []driver.SyncMessage{{Peer: "alice", Type: 1, Text: syncString("b")}}},
	}}
	p, err := newWithDriver(Options{SyncInterval: time.Hour}, driverConfig{account: r})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var ready bool
	n := 0
	p.On(schemas.PuppetEventNameReady, func(...any) {
		if e := p.WaitInitialSync(ctx); e != nil {
			t.Error(e)
		}
		ready = true
	})
	p.On(schemas.PuppetEventNameMessage, func(...any) {
		if !ready {
			t.Error("message before ready")
		}
		select {
		case <-r.saveStarted:
			t.Error("cursor committed before delivery")
		default:
		}
		n++
	})
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	select {
	case <-r.saveStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if n != 2 {
		t.Fatalf("delivered %d messages", n)
	}
}

func TestRejectedSyncNotReady(t *testing.T) {
	rejection := &driver.ServiceRejected{Service: "sync", Code: -1}
	r := &fakeRuntime{syncErr: rejection}
	p, err := newWithDriver(Options{}, driverConfig{account: r})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !errors.Is(p.WaitInitialSync(ctx), rejection) {
		t.Fatal("rejected sync reported success")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.started || p.syncCancel != nil {
		t.Fatal("sync still running")
	}
}

func TestOversizeMediaBypassesCache(t *testing.T) {
	r := &fakeMediaRuntime{fileBytes: make([]byte, (64<<20)+1)}
	p, err := newWithDriver(Options{DisableSync: true}, driverConfig{account: r})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	id, ok := p.processSyncMessage(driver.SyncMessage{Peer: "alice", Type: 49, Text: syncString("<msg><appmsg><title>spec.pdf</title><type>6</type><appattach><aeskey>private</aeskey></appattach></appmsg></msg>")}, false)
	if !ok {
		t.Fatal("store failed")
	}
	payload, err := p.MessageRawPayload(id)
	if err != nil || payload.Text != "" || payload.FileName != "spec.pdf" {
		t.Fatalf("unsafe payload: %+v %v", payload, err)
	}
	fb, err := p.MessageFile(id)
	if err != nil || fb.Name != "spec.pdf" || r.fileCalls != 1 {
		t.Fatalf("download: %v", err)
	}
}

type failingSnapshot struct{ calls int }

func (*failingSnapshot) LoadRuntimeState(context.Context, string) (*driver.RuntimeState, error) {
	return nil, nil
}

func (s *failingSnapshot) SaveRuntimeState(context.Context, string, *driver.RuntimeState) error {
	s.calls++
	if s.calls == 1 {
		return errors.New("disk full")
	}
	return nil
}

func TestSnapshotRetryAndOverlayConfirmation(t *testing.T) {
	r := &fakeRuntime{roomResult: driver.RoomMutationReceipt{Accepted: true}}
	store := new(failingSnapshot)
	p, err := newWithDriver(Options{DisableSync: true}, driverConfig{account: r, runtimeStore: store})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Start(); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	ctx := context.Background()
	const room = "123@chatroom"
	if err = p.SetRoomTopic(room, "first"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		p.handleSyncContact(ctx, r, driver.SyncContact{Username: room, Nickname: name})
	}
	if topic, e := p.RoomTopic(room); e != nil || topic != "second" {
		t.Fatalf("stale topic %q: %v", topic, e)
	}
	if p.persistRuntimeState(ctx) || !p.persistRuntimeState(ctx) || store.calls != 2 {
		t.Fatal("failed snapshot not retried")
	}
	p.store = newMessageStore(2)
	for _, k := range []string{"a", "b", "c", "d"} {
		p.processSyncMessage(driver.SyncMessage{Peer: "a", Type: 1, DedupeKey: k}, false)
	}
	if len(p.store.seen) != 2 || len(p.store.keys) != 2 {
		t.Fatal("dedupe not bounded")
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := p.ForRequest(cancelCtx).MessageSendText("alice", "no"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
