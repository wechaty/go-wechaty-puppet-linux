package puppetlinux

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wechaty/go-wechaty-puppet-linux/internal/client"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/driver"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/model"
	"github.com/wechaty/go-wechaty-puppet-linux/internal/storage/credential"
	internalstore "github.com/wechaty/go-wechaty-puppet-linux/internal/store"
)

const (
	defaultComputerNameFallback = "Linux"
	maxComputerNameBytes        = 255
	defaultRecoveryTimeout      = 90 * time.Second
)

// DefaultDeviceType returns the standard Linux PC WeChat 4.x device profile
// string mapped from runtime.GOARCH ("UnifiedPCLinux x86_64",
// "UnifiedPCLinux aarch64", or "UnifiedPCLinux loongarch64"), falling back to
// "UnifiedPCLinux x86_64" on other architectures.
func DefaultDeviceType() string {
	return client.DefaultDeviceType()
}

// DefaultComputerName returns the sanitized local OS hostname (via
// os.Hostname) for login display and device identification, falling back to
// "Linux" when unavailable or generic (e.g. "localhost").
func DefaultComputerName() string {
	return resolveDefaultComputerName()
}

func resolveDefaultComputerName() string {
	return resolveDefaultComputerNameWith(os.Hostname)
}

func resolveDefaultComputerNameWith(hostnameFn func() (string, error)) string {
	if hostnameFn == nil {
		return defaultComputerNameFallback
	}
	host, err := hostnameFn()
	if err != nil {
		return defaultComputerNameFallback
	}
	return sanitizeComputerName(host)
}

func sanitizeComputerName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultComputerNameFallback
	}

	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); {
		r, size := utf8.DecodeRuneInString(trimmed[i:])
		if r == utf8.RuneError && size == 1 {
			i++
			continue
		}
		i += size
		if unicode.IsControl(r) {
			continue
		}
		if b.Len() == 0 && unicode.IsSpace(r) {
			continue
		}
		if b.Len()+size > maxComputerNameBytes {
			break
		}
		b.WriteRune(r)
	}

	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" ||
		strings.EqualFold(cleaned, "localhost") ||
		strings.EqualFold(cleaned, "localhost.localdomain") {
		return defaultComputerNameFallback
	}
	return cleaned
}

// Store is a backend-neutral object store contract used for encrypted
// credentials and runtime inventory persistence.
type Store interface {
	fs.FS
	fs.StatFS
	fs.ReadDirFS

	OpenContext(ctx context.Context, name string) (fs.File, error)
	Put(ctx context.Context, name string, reader io.Reader, size int64) error
	Delete(ctx context.Context, name string) error
}

// NewMemoryStore constructs an in-memory Store suitable for tests or ephemeral bots.
func NewMemoryStore() Store {
	return internalstore.NewMemoryStore()
}

// NewLocalStore constructs a private (0700/0600) directory-backed Store.
func NewLocalStore(root string) (Store, error) {
	s, err := internalstore.NewLocalStore(root)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// KeyProvider supplies a 32-byte AES-256 key used to encrypt persisted login
// credentials (for example from a KMS or secret manager).
type KeyProvider interface {
	Key() ([]byte, error)
}

// StaticKeyProvider returns a fixed 32-byte AES-256 encryption key.
type StaticKeyProvider []byte

// Key returns a copy of the configured 32-byte key.
func (k StaticKeyProvider) Key() ([]byte, error) {
	if len(k) != 32 {
		return nil, fmt.Errorf("wechaty-puppet-linux: invalid static key length %d (want 32)", len(k))
	}
	return append([]byte(nil), k...), nil
}

// VoiceTranscoder optionally converts non-SILK audio files (for example
// WAV/MP3/OGG via an external codec or ffmpeg) into a WeChat-compatible SILK
// v3 byte stream while keeping default builds pure Go (CGO_ENABLED=0).
type VoiceTranscoder interface {
	EncodeSILK(ctx context.Context, fileName string, data []byte) (silkBytes []byte, durationMS uint32, err error)
}

// RecoveryEvent reports non-secret session recovery milestones.
type RecoveryEvent struct {
	Stage   string // "auto-auth", "session", "saved-device", "qr"
	Message string
	Err     error
}

// InitProgressEvent reports non-secret startup initialization milestones
// while PuppetLinux bootstraps contacts, catches up initial NewSync pages,
// replays deferred offline messages, and finishes remaining backlog catch-up.
type InitProgressEvent struct {
	Stage     string // "bootstrap", "sync", "replay", "catchup", "ready"
	Message   string
	Completed int
	Total     int
	Done      bool
	Err       error
}

// TransportOptions optionally customizes native MMTLS transport parameters.
type TransportOptions struct {
	LongHost       string
	ShortHost      string
	Timeout        time.Duration
	ReceiveBudget  int
	DialContext    func(ctx context.Context, network, address string) (net.Conn, error)
	HTTPClient     *http.Client
	EnableLANLogin bool
}

// Options configures a PuppetLinux instance created by NewPuppetLinux or
// NewPuppetLinuxWithContext.
type Options struct {
	// StateDir is the private (0700) directory where encrypted credentials,
	// NewSync cursors, and online contact/room snapshots are persisted.
	// Leave empty (with Store == nil) to run purely in memory.
	StateDir string
	// Store optionally supplies a custom Store backend for credentials (when
	// KeyProvider is set) and runtime inventory state.
	Store Store
	// KeyProvider optionally supplies the 32-byte AES-256 encryption key.
	// When nil and StateDir is set, a local 0600 key file is created at
	// <StateDir>/ticket.key.
	KeyProvider KeyProvider
	// ComputerName is displayed during login approval (defaults to
	// DefaultComputerName(), reading os.Hostname with "Linux" fallback).
	ComputerName string
	// DeviceType is the native device profile string (defaults to
	// DefaultDeviceType(), mapping runtime.GOARCH to "UnifiedPCLinux x86_64",
	// "UnifiedPCLinux aarch64", or "UnifiedPCLinux loongarch64").
	DeviceType string
	// FreshLogin ignores any persisted login ticket and forces QR login.
	FreshLogin bool
	// DisablePersistence disables ticket, sync cursor, and runtime inventory storage.
	DisablePersistence bool
	// RecoveryTimeout bounds automatic session recovery (default 90s).
	RecoveryTimeout time.Duration
	// Transport optionally customizes MMTLS transport endpoints and timeouts.
	Transport TransportOptions
	// OnRecoveryEvent receives non-secret session recovery lifecycle updates.
	OnRecoveryEvent func(RecoveryEvent)
	// OnInitProgress optionally receives non-secret startup bootstrap, initial
	// sync, offline replay, and backlog catch-up progress updates until live
	// real-time message handling begins.
	OnInitProgress func(InitProgressEvent)

	// DisableBootstrap skips startup InitContacts pagination when true.
	DisableBootstrap bool
	// DisableSync disables the background NewSync poller.
	DisableSync bool
	// PollInterval is the QR login poll interval (default 2s).
	PollInterval time.Duration
	// LoginTimeout bounds QR login (default 300s) unless DisableLoginTimeout is true.
	LoginTimeout time.Duration
	// DisableLoginTimeout disables the overall LoginTimeout deadline so QR login
	// keeps running (refreshing expired QR codes when enabled) until login or Stop.
	DisableLoginTimeout bool
	// DisableQRAutoRefresh stops after a single QR expires, is cancelled, or is
	// rejected instead of automatically requesting a fresh QR code.
	DisableQRAutoRefresh bool
	// QRRefreshInterval is the delay before requesting a fresh QR code after
	// expiration, cancellation, or rejection (default 2s).
	QRRefreshInterval time.Duration
	// MaxQRRefreshes caps automatic QR refreshes after the initial QR code
	// (0 allows unlimited refreshes until LoginTimeout or Stop).
	MaxQRRefreshes int
	// SyncInterval is the NewSync poll interval (default 2s).
	SyncInterval time.Duration
	// HeartbeatInterval bounds periodic heartbeat events emitted by the sync
	// runtime (default 60s).
	HeartbeatInterval time.Duration
	// SendTimeout bounds one message send, recall, room mutation, friend request
	// or contact mutation (default 30s). File sends use MediaTimeout instead.
	SendTimeout time.Duration
	// MediaTimeout bounds one file send: the local read, CDN upload and
	// submission (default 5m). A FileBox reader that blocks inside Read cannot
	// be interrupted.
	MediaTimeout time.Duration
	// LogoutTimeout bounds one native logout (default 30s).
	LogoutTimeout time.Duration
	// MaxFileBytes bounds outgoing file reads in MessageSendFile (default 100 MiB,
	// capped at 512 MiB).
	MaxFileBytes int
	// VoiceTranscoder optionally converts non-SILK audio files into SILK v3.
	VoiceTranscoder VoiceTranscoder
	// QRCodeFormat controls how login QR codes are formatted in OnScan events.
	// The default (QRCodeFormatAuto) decodes the QR PNG into its URL text and
	// falls back to a PNG data URI if decoding fails.
	QRCodeFormat QRCodeFormat
	// OnQRCode always receives the raw QR PNG bytes regardless of QRCodeFormat.
	OnQRCode func(png []byte)
}

// QRCodeFormat selects how login QR PNG bytes are represented in Scan events.
type QRCodeFormat string

const (
	// QRCodeFormatAuto decodes the login QR PNG into its URL text for OnScan
	// and falls back to a PNG data URI if decoding fails.
	QRCodeFormatAuto QRCodeFormat = ""
	// QRCodeFormatDataURI always emits a data:image/png;base64,... URI in OnScan.
	QRCodeFormatDataURI QRCodeFormat = "data-uri"
)

type recoverSessionFunc func(context.Context, *client.LoginClient, *credential.Store, *client.AccountState, client.AccountOptions, string, func(credential.RecoveryEvent)) (driver.AccountSession, string, error)

type driverConfig struct {
	login                driver.LoginService
	account              driver.AccountSession
	profile              model.ProfileReader
	runtimeStore         driver.RuntimeStateStore
	recoverSession       recoverSessionFunc
	requireExternalLogin bool
}
