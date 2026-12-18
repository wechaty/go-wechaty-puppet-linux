package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pbwechaty "github.com/wechaty/go-grpc/wechaty"
	pbwechatypuppet "github.com/wechaty/go-grpc/wechaty/puppet"
	wechatypuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
	"github.com/wechaty/go-wechaty/wechaty-puppet/filebox"
	"github.com/wechaty/go-wechaty/wechaty-puppet/schemas"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	puppetlinux "github.com/wechaty/go-wechaty-puppet-linux"
)

type stubPuppet struct {
	*wechatypuppet.Puppet

	mu           sync.Mutex
	started      atomic.Bool
	startCount   atomic.Int32
	stopCount    atomic.Int32
	selfID       string
	lastDing     string
	lastSentText string
	lastSentFile []byte
	lastSentName string

	contacts map[string]*schemas.ContactPayload
	rooms    map[string]*schemas.RoomPayload
	messages map[string]*schemas.MessagePayload
	tags     map[string][]string
	fileData map[string][]byte
	errNext  error
}

func newStubPuppet(t *testing.T) *stubPuppet {
	t.Helper()
	base, err := wechatypuppet.NewPuppet(wechatypuppet.Option{})
	if err != nil {
		t.Fatalf("NewPuppet: %v", err)
	}
	s := &stubPuppet{
		Puppet:   base,
		contacts: make(map[string]*schemas.ContactPayload),
		rooms:    make(map[string]*schemas.RoomPayload),
		messages: make(map[string]*schemas.MessagePayload),
		tags:     make(map[string][]string),
		fileData: make(map[string][]byte),
	}
	base.SetPuppetImplementation(s)
	return s
}

func (s *stubPuppet) SelfID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selfID
}

func (s *stubPuppet) setSelfID(id string) {
	s.mu.Lock()
	s.selfID = id
	s.mu.Unlock()
	s.SetID(id)
}

func (s *stubPuppet) Start() error {
	s.started.Store(true)
	s.startCount.Add(1)
	return nil
}

func (s *stubPuppet) Stop() {
	s.started.Store(false)
	s.stopCount.Add(1)
	s.setSelfID("")
}

func (s *stubPuppet) Logout() error {
	id := s.SelfID()
	s.setSelfID("")
	s.Emit(schemas.PuppetEventNameLogout, &schemas.EventLogoutPayload{ContactId: id, Data: "logout"})
	return nil
}

func (s *stubPuppet) Ding(data string) {
	s.mu.Lock()
	s.lastDing = data
	s.mu.Unlock()
	s.Emit(schemas.PuppetEventNameDong, &schemas.EventDongPayload{Data: data})
}

func (s *stubPuppet) ContactList() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.errNext != nil {
		err := s.errNext
		s.errNext = nil
		return nil, err
	}
	out := make([]string, 0, len(s.contacts))
	for id := range s.contacts {
		out = append(out, id)
	}
	return out, nil
}

func (s *stubPuppet) ContactRawPayload(id string) (*schemas.ContactPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.contacts[id]
	if !ok {
		return nil, puppetlinux.ErrNotFound
	}
	return c, nil
}

func (s *stubPuppet) ContactAlias(id string) (string, error) {
	c, err := s.ContactRawPayload(id)
	if err != nil {
		return "", err
	}
	return c.Alias, nil
}

func (s *stubPuppet) SetContactAlias(id, alias string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.contacts[id]
	if !ok {
		return puppetlinux.ErrNotFound
	}
	c.Alias = alias
	return nil
}

func (s *stubPuppet) ContactAvatar(id string) (*filebox.FileBox, error) {
	return nil, puppetlinux.ErrUnsupported
}
func (s *stubPuppet) SetContactAvatar(string, *filebox.FileBox) error {
	return puppetlinux.ErrUnsupported
}
func (s *stubPuppet) ContactQRCode(string) (string, error)        { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) SetContactSelfName(string) error           { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) ContactSelfQRCode() (string, error)        { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) SetContactSelfSignature(string) error      { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) MessageContact(string) (string, error)     { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) MessageRecall(string) (bool, error)        { return false, puppetlinux.ErrUnsupported }
func (s *stubPuppet) MessageLocation(string) (*schemas.LocationPayload, error) {
	return nil, puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageSendLocation(string, *schemas.LocationPayload) (string, error) {
	return "", puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageSendContact(string, string) (string, error) {
	return "", puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageSendMiniProgram(string, *schemas.MiniProgramPayload) (string, error) {
	return "", puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageRawMiniProgramPayload(string) (*schemas.MiniProgramPayload, error) {
	return nil, puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageSendURL(string, *schemas.UrlLinkPayload) (string, error) {
	return "", puppetlinux.ErrUnsupported
}
func (s *stubPuppet) MessageURL(string) (*schemas.UrlLinkPayload, error) {
	return nil, puppetlinux.ErrUnsupported
}

func (s *stubPuppet) MessageRawPayload(id string) (*schemas.MessagePayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.messages[id]
	if !ok {
		return nil, puppetlinux.ErrNotFound
	}
	return m, nil
}

func (s *stubPuppet) MessageFile(id string) (*filebox.FileBox, error) {
	s.mu.Lock()
	data, ok := s.fileData[id]
	m := s.messages[id]
	s.mu.Unlock()
	if !ok {
		return nil, puppetlinux.ErrNotFound
	}
	name := "attachment.bin"
	if m != nil && m.FileName != "" {
		name = m.FileName
	}
	return filebox.FromStream(bytes.NewReader(data), filebox.WithName(name)), nil
}

func (s *stubPuppet) MessageImage(id string, _ schemas.ImageType) (*filebox.FileBox, error) {
	return s.MessageFile(id)
}

func (s *stubPuppet) MessageSendText(conversationID, text string, _ ...string) (string, error) {
	s.mu.Lock()
	s.lastSentText = conversationID + ":" + text
	s.mu.Unlock()
	return "sent-text-1", nil
}

func (s *stubPuppet) MessageSendFile(_ string, fb *filebox.FileBox) (string, error) {
	data, err := fb.ToBytes()
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.lastSentFile = data
	s.lastSentName = fb.Name
	s.mu.Unlock()
	return "sent-file-1", nil
}

func (s *stubPuppet) RoomRawPayload(id string) (*schemas.RoomPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.rooms[id]
	if !ok {
		return nil, puppetlinux.ErrNotFound
	}
	return r, nil
}

func (s *stubPuppet) RoomList() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.rooms))
	for id := range s.rooms {
		out = append(out, id)
	}
	return out, nil
}

func (s *stubPuppet) RoomDel(string, string) error                  { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomAvatar(string) (*filebox.FileBox, error)   { return nil, puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomAdd(string, string) error                  { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) SetRoomTopic(string, string) error             { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomTopic(string) (string, error)              { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomCreate([]string, string) (string, error)   { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomQuit(string) error                         { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomQRCode(string) (string, error)             { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomMemberList(id string) ([]string, error) {
	r, err := s.RoomRawPayload(id)
	if err != nil {
		return nil, err
	}
	return r.MemberIdList, nil
}
func (s *stubPuppet) RoomMemberRawPayload(string, string) (*schemas.RoomMemberPayload, error) {
	return nil, puppetlinux.ErrNotFound
}
func (s *stubPuppet) SetRoomAnnounce(string, string) error                   { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomAnnounce(string) (string, error)                    { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomInvitationAccept(string) error                      { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) RoomInvitationRawPayload(string) (*schemas.RoomInvitationPayload, error) {
	return nil, puppetlinux.ErrUnsupported
}
func (s *stubPuppet) FriendshipSearchPhone(string) (string, error)           { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) FriendshipSearchWeixin(string) (string, error)          { return "", puppetlinux.ErrUnsupported }
func (s *stubPuppet) FriendshipRawPayload(string) (*schemas.FriendshipPayload, error) {
	return nil, puppetlinux.ErrNotFound
}
func (s *stubPuppet) FriendshipAdd(string, string) error                     { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) FriendshipAccept(string) error                          { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) TagContactAdd(string, string) error                     { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) TagContactRemove(string, string) error                  { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) TagContactDelete(string) error                          { return puppetlinux.ErrUnsupported }
func (s *stubPuppet) TagContactList(contactID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.tags[contactID]...), nil
}

func startTestServer(t *testing.T, opts Options) *Server {
	t.Helper()
	if opts.Address == "" {
		opts.Address = "127.0.0.1:0"
	}
	srv, err := NewServer(opts)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("Server.Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	})
	return srv
}

func selfSignedCertPEM(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})
	return certPEM, keyPEM
}

func TestServerAuthAndHealthBypass(t *testing.T) {
	puppet := newStubPuppet(t)
	srv := startTestServer(t, Options{
		Puppet: puppet,
		Token:  "insecure_secret-123",
	})

	conn, err := grpc.Dial(srv.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	// Health check must work without token.
	healthClient := grpc_health_v1.NewHealthClient(conn)
	hc, err := healthClient.Check(context.Background(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil || hc.GetStatus() != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("health check = %v, %v", hc, err)
	}

	client := pbwechaty.NewPuppetClient(conn)

	// Missing token -> Unauthenticated.
	if _, err := client.Version(context.Background(), &pbwechatypuppet.VersionRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("missing token code = %v, want Unauthenticated", status.Code(err))
	}

	// Wrong authorization token -> Unauthenticated.
	wrongCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Wechaty wrong"))
	if _, err := client.Version(wrongCtx, &pbwechatypuppet.VersionRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("wrong token code = %v, want Unauthenticated", status.Code(err))
	}

	// Valid Wechaty authorization token -> OK.
	okCtx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Wechaty insecure_secret-123"))
	ver, err := client.Version(okCtx, &pbwechatypuppet.VersionRequest{})
	if err != nil || ver.GetVersion() != defaultVersion {
		t.Fatalf("version = %v, %v", ver, err)
	}

	// Valid :authority token (go-wechaty v0.4.15 insecure pattern) -> OK.
	authConn, err := grpc.Dial(
		srv.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithAuthority("insecure_secret-123"),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = authConn.Close() }()
	ver2, err := pbwechaty.NewPuppetClient(authConn).Version(context.Background(), &pbwechatypuppet.VersionRequest{})
	if err != nil || ver2.GetVersion() != defaultVersion {
		t.Fatalf(":authority version = %v, %v", ver2, err)
	}
}

func TestServerTLSConnection(t *testing.T) {
	puppet := newStubPuppet(t)
	certPEM, keyPEM := selfSignedCertPEM(t)
	srv := startTestServer(t, Options{
		Puppet:  puppet,
		Token:   "tls-token-1",
		Version: "1.2.3",
		TLS: &TLSConfig{
			CertPEM: certPEM,
			KeyPEM:  keyPEM,
		},
	})

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to parse self-signed cert")
	}
	creds := credentials.NewTLS(&tls.Config{
		RootCAs:    pool,
		ServerName: "localhost",
	})
	conn, err := grpc.Dial(srv.Addr().String(), grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("authorization", "Wechaty tls-token-1"))
	ver, err := pbwechaty.NewPuppetClient(conn).Version(ctx, &pbwechatypuppet.VersionRequest{})
	if err != nil || ver.GetVersion() != "1.2.3" {
		t.Fatalf("TLS version = %v, %v", ver, err)
	}
}

func TestBlobStoreBoundsAndTTL(t *testing.T) {
	now := time.Unix(1700000000, 0)
	store := newBlobStore(10, 15, 5*time.Second)
	store.now = func() time.Time { return now }
	defer store.Close()

	if _, err := store.Put(make([]byte, 11)); !errors.Is(err, errBlobTooLarge) {
		t.Fatalf("oversized put = %v", err)
	}

	id1, err := store.Put([]byte("aaaaaaaa")) // 8 bytes
	if err != nil {
		t.Fatal(err)
	}
	id2, err := store.Put([]byte("bbbbbbbb")) // 8 bytes -> total 16 > 15, evicts id1
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Get(id1); ok {
		t.Fatal("id1 should have been evicted by maxTotalBytes")
	}
	if got, ok := store.Get(id2); !ok || string(got) != "bbbbbbbb" {
		t.Fatalf("id2 = %q, %t", got, ok)
	}

	now = now.Add(6 * time.Second)
	if _, ok := store.Get(id2); ok {
		t.Fatal("id2 should have expired after TTL")
	}
}

func TestServerUploadDownloadAndFileBox(t *testing.T) {
	puppet := newStubPuppet(t)
	large := bytes.Repeat([]byte("X"), 4096)
	puppet.messages["msg-large"] = &schemas.MessagePayload{
		MessagePayloadBase: schemas.MessagePayloadBase{
			Id:       "msg-large",
			FileName: "large.bin",
			Type:     schemas.MessageTypeAttachment,
		},
	}
	puppet.fileData["msg-large"] = large

	srv := startTestServer(t, Options{
		Puppet:                 puppet,
		Token:                  "blob-tok",
		InlineFileBoxThreshold: 64,
		MaxBlobBytes:           16 * 1024,
	})

	conn, err := grpc.Dial(
		srv.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithAuthority("blob-tok"),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := pbwechaty.NewPuppetClient(conn)

	// Upload + Download roundtrip.
	up, err := client.Upload(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	wantUpload := []byte("hello-stream-upload")
	if err := up.Send(&pbwechatypuppet.UploadRequest{Chunk: wantUpload}); err != nil {
		t.Fatal(err)
	}
	upResp, err := up.CloseAndRecv()
	if err != nil || upResp.GetId() == "" {
		t.Fatalf("upload resp = %v, %v", upResp, err)
	}

	dl, err := client.Download(context.Background(), &pbwechatypuppet.DownloadRequest{Id: upResp.GetId()})
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	for {
		chunk, err := dl.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got.Write(chunk.GetChunk())
	}
	if !bytes.Equal(got.Bytes(), wantUpload) {
		t.Fatalf("downloaded = %q, want %q", got.Bytes(), wantUpload)
	}

	// MessageFile promotes >64 byte payload into UUID FileBox backed by Download RPC.
	mfResp, err := client.MessageFile(context.Background(), &pbwechatypuppet.MessageFileRequest{Id: "msg-large"})
	if err != nil {
		t.Fatal(err)
	}
	var wire wireFileBoxJSON
	if err := json.Unmarshal([]byte(mfResp.GetFileBox()), &wire); err != nil {
		t.Fatal(err)
	}
	if wire.Type != filebox.TypeUuid || wire.UUID == "" || wire.Name != "large.bin" {
		t.Fatalf("wire FileBox = %+v", wire)
	}

	// Send file referencing that UUID FileBox resolves blob locally without touching global filebox UUID hooks.
	sendResp, err := client.MessageSendFile(context.Background(), &pbwechatypuppet.MessageSendFileRequest{
		ConversationId: "alice",
		FileBox:        mfResp.GetFileBox(),
	})
	if err != nil || sendResp.GetId() != "sent-file-1" {
		t.Fatalf("MessageSendFile = %v, %v", sendResp, err)
	}
	puppet.mu.Lock()
	gotSent := append([]byte(nil), puppet.lastSentFile...)
	gotName := puppet.lastSentName
	puppet.mu.Unlock()
	if !bytes.Equal(gotSent, large) || gotName != "large.bin" {
		t.Fatalf("received file len=%d name=%q", len(gotSent), gotName)
	}
}

func TestServerEventReplayAndErrorMapping(t *testing.T) {
	puppet := newStubPuppet(t)
	srv := startTestServer(t, Options{
		Puppet:                 puppet,
		Token:                  "ev-tok",
		DisablePuppetLifecycle: true,
	})
	if puppet.startCount.Load() != 0 {
		t.Fatalf("DisablePuppetLifecycle ignored")
	}

	// Emit scan before subscriber connects; late subscriber must receive replayed scan.
	puppet.Emit(schemas.PuppetEventNameScan, &schemas.EventScanPayload{
		Status: schemas.ScanStatusWaiting,
		QrCode: "https://login.weixin.qq.com/l/replay",
		BaseEventPayload: schemas.BaseEventPayload{
			Data: "waiting",
		},
	})

	conn, err := grpc.Dial(
		srv.Addr().String(),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithAuthority("ev-tok"),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := pbwechaty.NewPuppetClient(conn)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := client.Event(ctx, &pbwechatypuppet.EventRequest{})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if ev.GetType() != pbwechatypuppet.EventType_EVENT_TYPE_SCAN || !strings.Contains(ev.GetPayload(), "replay") {
		t.Fatalf("first event = %+v", ev)
	}

	// Error mapping checks.
	if _, err := client.RoomQRCode(context.Background(), &pbwechatypuppet.RoomQRCodeRequest{Id: "r1"}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("ErrUnsupported -> %v", status.Code(err))
	}
	if _, err := client.ContactPayload(context.Background(), &pbwechatypuppet.ContactPayloadRequest{Id: "missing"}); status.Code(err) != codes.NotFound {
		t.Fatalf("ErrNotFound -> %v", status.Code(err))
	}
	puppet.errNext = fmt.Errorf("wrapped: %w", puppetlinux.ErrSendUncertain)
	if _, err := client.ContactList(context.Background(), &pbwechatypuppet.ContactListRequest{}); status.Code(err) != codes.Aborted {
		t.Fatalf("ErrSendUncertain -> %v", status.Code(err))
	}

	// Remote Stop should NOT stop underlying puppet when AllowRemoteStop is false.
	if _, err := client.Stop(context.Background(), &pbwechatypuppet.StopRequest{}); err != nil {
		t.Fatal(err)
	}
	if puppet.stopCount.Load() != 0 {
		t.Fatal("AllowRemoteStop=false should not stop puppet")
	}
}

func TestEventHubClearsStaleScanOnTimeoutAndReplaysRefreshedQR(t *testing.T) {
	puppet := newStubPuppet(t)
	hub := newEventHub(puppet, 16, nil)
	defer hub.Close()

	puppet.Emit(schemas.PuppetEventNameScan, &schemas.EventScanPayload{
		Status: schemas.ScanStatusWaiting,
		QrCode: "https://login.weixin.qq.com/l/old",
	})
	puppet.Emit(schemas.PuppetEventNameScan, &schemas.EventScanPayload{
		Status: schemas.ScanStatusTimeout,
		QrCode: "https://login.weixin.qq.com/l/old",
	})

	_, initialAfterTimeout, unsub1 := hub.subscribe()
	unsub1()
	if len(initialAfterTimeout) != 0 {
		t.Fatalf("expected stale expired scan to be cleared, got %+v", initialAfterTimeout)
	}

	puppet.Emit(schemas.PuppetEventNameScan, &schemas.EventScanPayload{
		Status: schemas.ScanStatusWaiting,
		QrCode: "https://login.weixin.qq.com/l/fresh",
	})
	_, initialFresh, unsub2 := hub.subscribe()
	defer unsub2()
	if len(initialFresh) != 1 || !strings.Contains(initialFresh[0].GetPayload(), "fresh") {
		t.Fatalf("expected refreshed scan replay, got %+v", initialFresh)
	}
}
