// Package service exposes a Wechaty Puppet gRPC Service server and discovery
// reporters backed by a wechaty-puppet IPuppetAbstract implementation.
package service

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"time"

	wechatypuppet "github.com/wechaty/go-wechaty/wechaty-puppet"
)

const (
	defaultAddress                = ":8788"
	defaultVersion                = "0.1.0"
	defaultMaxMessageBytes        = 32 << 20
	defaultMaxBlobBytes           = 32 << 20
	defaultMaxBlobTotalBytes      = 256 << 20
	defaultBlobTTL                = 15 * time.Minute
	defaultInlineFileBoxThreshold = 64 * 1024
	defaultEventQueueSize         = 256
	defaultShutdownGrace          = 5 * time.Second
)

// Logger receives diagnostic logs emitted by the service package.
type Logger interface {
	Printf(format string, args ...any)
}

// TLSConfig configures server-side TLS (and optional mTLS client CA verification).
type TLSConfig struct {
	CertFile     string
	KeyFile      string
	CertPEM      []byte
	KeyPEM       []byte
	ClientCAFile string
}

func (c *TLSConfig) buildServerTLS() (*tls.Config, error) {
	var (
		cert tls.Certificate
		err  error
	)
	switch {
	case len(c.CertPEM) > 0 || len(c.KeyPEM) > 0:
		if len(c.CertPEM) == 0 || len(c.KeyPEM) == 0 {
			return nil, errors.New("service: both CertPEM and KeyPEM are required")
		}
		cert, err = tls.X509KeyPair(c.CertPEM, c.KeyPEM)
	case c.CertFile != "" || c.KeyFile != "":
		if c.CertFile == "" || c.KeyFile == "" {
			return nil, errors.New("service: both CertFile and KeyFile are required")
		}
		cert, err = tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	default:
		return nil, errors.New("service: TLSConfig requires certificate and key")
	}
	if err != nil {
		return nil, fmt.Errorf("service: load TLS key pair: %w", err)
	}

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}
	if c.ClientCAFile != "" {
		caPEM, err := os.ReadFile(c.ClientCAFile)
		if err != nil {
			return nil, fmt.Errorf("service: read client CA: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, errors.New("service: parse client CA PEM")
		}
		tlsCfg.ClientCAs = pool
		tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return tlsCfg, nil
}

// Options configures a remote Wechaty Puppet Service gRPC Server.
type Options struct {
	// Puppet is the underlying Wechaty puppet implementation (required).
	Puppet wechatypuppet.IPuppetAbstract
	// Token is the shared authentication token required on all Puppet RPCs.
	Token string
	// Address is the TCP listen address used by Server.Start (default ":8788").
	Address string
	// AdvertiseHost overrides the host reported to DiscoveryReporter.
	AdvertiseHost string
	// AdvertisePort overrides the port reported to DiscoveryReporter.
	// When zero, the actual bound listener port is reported.
	AdvertisePort int
	// TLS enables TLS when non-nil; when nil, insecure gRPC is served for
	// compatibility with go-wechaty v0.4.15 puppet-service clients.
	TLS *TLSConfig
	// Version is returned by the Version RPC (default "0.1.0").
	Version string
	// MaxMessageBytes bounds inbound/outbound gRPC message sizes (default 32 MiB).
	MaxMessageBytes int
	// MaxBlobBytes bounds each uploaded or downloadable FileBox blob (default 32 MiB).
	MaxBlobBytes int
	// MaxBlobTotalBytes bounds total memory held by the in-memory blob store (default 256 MiB).
	MaxBlobTotalBytes int64
	// BlobTTL sets the expiration lifetime for uploaded/issued blob UUIDs (default 15m).
	BlobTTL time.Duration
	// InlineFileBoxThreshold controls when binary FileBox payloads switch from inline base64 to UUID blobs (default 64 KiB).
	InlineFileBoxThreshold int
	// EventQueueSize bounds the per-subscriber Event stream buffer (default 256).
	EventQueueSize int
	// AllowRemoteStop allows an authenticated client Stop RPC to call Puppet.Stop().
	// By default false, keeping a shared host puppet running across client disconnects.
	AllowRemoteStop bool
	// DisablePuppetLifecycle prevents Server.Start/Stop from calling Puppet.Start()/Stop().
	DisablePuppetLifecycle bool
	// Discovery optionally reports the service endpoint and handles Chatie port queries.
	Discovery DiscoveryReporter
	// Logger receives non-fatal server and discovery logs.
	Logger Logger
}

func (o Options) withDefaults() Options {
	if o.Address == "" {
		o.Address = defaultAddress
	}
	if o.Version == "" {
		o.Version = defaultVersion
	}
	if o.MaxMessageBytes <= 0 {
		o.MaxMessageBytes = defaultMaxMessageBytes
	}
	if o.MaxBlobBytes <= 0 {
		o.MaxBlobBytes = defaultMaxBlobBytes
	}
	if o.MaxBlobTotalBytes <= 0 {
		o.MaxBlobTotalBytes = defaultMaxBlobTotalBytes
	}
	if o.BlobTTL <= 0 {
		o.BlobTTL = defaultBlobTTL
	}
	if o.InlineFileBoxThreshold <= 0 {
		o.InlineFileBoxThreshold = defaultInlineFileBoxThreshold
	}
	if o.EventQueueSize <= 0 {
		o.EventQueueSize = defaultEventQueueSize
	}
	return o
}
