# go-wechaty-puppet-linux

[![Go Reference](https://pkg.go.dev/badge/github.com/wechaty/go-wechaty-puppet-linux.svg)](https://pkg.go.dev/github.com/wechaty/go-wechaty-puppet-linux)
[![CI](https://github.com/wechaty/go-wechaty-puppet-linux/actions/workflows/ci.yml/badge.svg)](https://github.com/wechaty/go-wechaty-puppet-linux/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Powered by Wechaty](https://img.shields.io/badge/Powered%20By-Wechaty-brightgreen.svg)](https://github.com/wechaty)

English | [简体中文](README.zh-CN.md)

Cross-platform, pure-Go (`CGO_ENABLED=0`) [Wechaty](https://github.com/wechaty) / [go-wechaty](https://github.com/wechaty/go-wechaty) puppet implementing the **Linux PC WeChat protocol** (`-linux` refers to the WeChat protocol variant, not a Linux-only runtime requirement; it builds and runs on Linux, macOS, Windows, etc.). It works both as an **embedded in-process puppet** and as a **remote Wechaty Puppet Service gRPC server** (`service/`) with optional Chatie / HTTP service discovery reporting.

## Architecture

```mermaid
flowchart LR
  subgraph Builtin["Embedded Mode (examples/builtin-bot)"]
    Bot["go-wechaty Bot"] --> Puppet["PuppetLinux"]
  end

  subgraph Remote["Remote Puppet Service Mode (examples/service-server)"]
    Client["go-wechaty / Polyglot Wechaty Client"] -->|gRPC + Health + FileBox| Srv["service.Server"]
    Srv --> RPuppet["PuppetLinux"]
    Srv -->|WebSocket or HTTP| Disc["DiscoveryReporter (api.chatie.io / HTTP)"]
  end

  Puppet --> ClientCore["internal/client + MMTLS + CDN"]
  RPuppet --> ClientCore
  ClientCore --> Wire["internal/protocol/wire + pbwire + pb (proto2)"]
```

## Features

- **Cross-platform, Pure Go, zero CGO**: Compiles and runs on Linux, macOS, Windows, and other Go-supported platforms with `CGO_ENABLED=0`.
- **Proto2 wire schemas**: Message definitions in `proto/mm/*.proto` generate `internal/protocol/pb` with bounded strict decoding in `internal/protocol/pbwire`.
- **Auto-decoded & auto-refreshing login QR codes**: `QRCodeFormatAuto` (default) decodes login QR PNGs into URL strings for `OnScan` and falls back to PNG data URIs when needed; `Options.OnQRCode` always receives raw PNG bytes. Expired, cancelled, or rejected QR codes automatically refresh after `QRRefreshInterval` (default `2s`, configurable via `DisableQRAutoRefresh`, `MaxQRRefreshes`, and `DisableLoginTimeout`).
- **Built-in persistence & recovery**: Encrypted (`0700`/`0600`) ticket, `NewSync` cursor, and inventory snapshots when `StateDir` is configured.
- **Remote Wechaty Puppet Service (`service/`)**:
  - Compatible with both `github.com/wechaty/go-wechaty v0.4.15` (`insecure_<token>` / `:authority` / legacy `MessageFileStream` / `MessageSendFileStream`) and Polyglot Wechaty clients (`Wechaty <token>` + TLS + `Upload`/`Download` + `grpc.health.v1.Health`).
  - Built-in discovery reporting (`ChatieDiscoveryReporter` over `wss://api.chatie.io/v0/websocket` `io|0.0.1` and `HTTPDiscoveryReporter`).

## Runtime and upgrade notes

- With sync enabled, Login means authenticated; Ready follows the first bounded sync pass, not necessarily all history. Use `WaitInitialSync(ctx)` with a deadline. Stop allows restart; Close is terminal.
- Cursors advance after local message callbacks return. Interrupted deliveries may replay; deduplicate by stable sync IDs when a dedupe key exists. Remote streams have no per-message acknowledgement. While disconnected, only the last `EventQueueSize` messages are buffered in memory for the next subscriber. On critical overflow slow streams terminate with `ResourceExhausted`; reconnect and reconcile. Monitor `Server.EventOverflows()`.
- `StateDir` or a custom `Store + KeyProvider` encrypts credentials, cursors and snapshots. Legacy plaintext snapshots are migrated on read, then removed. Back up state and keys before upgrading; restore both to downgrade. A custom Store alone saves only unencrypted inventory.
- Use FileName, MessageFile or MessageImage rather than raw media XML in Text. Large FileBoxes can be single-use streams. Send streams over 1 MiB spool to private temporary files until the RPC ends; native codecs still require whole-file memory.

## Installation

```bash
go get github.com/wechaty/go-wechaty-puppet-linux
```

## Usage

### 1. Embedded Built-in Puppet

Use [`puppetlinux.NewPuppetLinux`](puppet.go) directly with `wechaty.NewWechaty`:

```go
puppet, err := puppetlinux.NewPuppetLinux(puppetlinux.Options{
	StateDir: ".wechaty-linux-state",
})
if err != nil {
	log.Fatal(err)
}
defer func() { _ = puppet.Close() }()

bot := wechaty.NewWechaty(wechaty.WithPuppet(puppet))
bot.OnScan(func(_ *wechaty.Context, qr string, status schemas.ScanStatus, data string) {
	if status == schemas.ScanStatusWaiting {
		qrterminal.Generate(qr, qrterminal.L, os.Stdout)
	}
	log.Printf("Scan [%s]: https://wechaty.js.org/qrcode/%s", status, url.QueryEscape(qr))
})
```

Run the full example:

```bash
go run ./examples/builtin-bot
```

See [examples/builtin-bot/main.go](examples/builtin-bot/main.go).

### 2. Remote Wechaty Puppet Service (`service/`)

#### Start the Puppet Service Server

```go
srv, err := service.NewServer(service.Options{
	Puppet:  puppet,
	Token:   "insecure_my-secret-token",
	Address: ":8788",
	Discovery: service.NewChatieDiscoveryReporter(service.ChatieDiscoveryOptions{}), // optional
})
```

Run with the provided host example:

```bash
WECHATY_PUPPET_SERVICE_TOKEN=insecure_my-secret-token \
WECHATY_PUPPET_SERVER_PORT=8788 \
WECHATY_DISCOVERY_MODE=chatie \
go run ./examples/service-server
```

Environment variables supported by [`examples/service-server/main.go`](examples/service-server/main.go):

- `WECHATY_PUPPET_SERVICE_TOKEN`: Required token (prefix with `insecure_` for `go-wechaty` insecure mode).
- `WECHATY_PUPPET_SERVER_PORT`: TCP listen port (default `8788`).
- `WECHATY_LINUX_STATE_DIR`: Local encrypted state directory (default `.wechaty-linux-service-state`).
- `WECHATY_LINUX_COMPUTER_NAME`: Optional login device display name (defaults to `os.Hostname()` with `"Linux"` fallback, matching standard Linux PC WeChat; in containers/pods with ephemeral hostnames, set a stable normal PC-style name to avoid triggering risk controls).
- `WECHATY_LINUX_DEVICE_TYPE`: Optional native device profile string (defaults to the current `runtime.GOARCH` mapped to `UnifiedPCLinux x86_64`, `UnifiedPCLinux aarch64`, or `UnifiedPCLinux loongarch64`, with `UnifiedPCLinux x86_64` fallback).
- `WECHATY_QR_FILE`: Optional file path to save raw login QR PNG bytes (disabled when unset).
- `WECHATY_TLS_CERT_FILE`, `WECHATY_TLS_KEY_FILE`: Optional TLS server certificate and key.
- `WECHATY_DISCOVERY_MODE`: `none` (default), `chatie`, or `http`.
- `WECHATY_DISCOVERY_URL`, `WECHATY_DISCOVERY_DEREGISTER_URL`: Custom Chatie WebSocket or HTTP discovery URLs.
- `WECHATY_ADVERTISE_HOST`, `WECHATY_ADVERTISE_PORT`: Optional advertised endpoint overrides for discovery.

#### Connect from Go or Polyglot Wechaty Clients

Go (`examples/service-client/main.go`):

```bash
WECHATY_PUPPET_SERVICE_TOKEN=insecure_my-secret-token \
WECHATY_PUPPET_SERVICE_ENDPOINT=127.0.0.1:8788 \
go run ./examples/service-client
```

TypeScript / Python / Java Polyglot Wechaty (when `WECHATY_TLS_CERT_FILE` is configured or behind TLS):

```bash
export WECHATY_PUPPET=wechaty-puppet-service
export WECHATY_PUPPET_SERVICE_TOKEN="insecure_my-secret-token"
export WECHATY_PUPPET_SERVICE_ENDPOINT="127.0.0.1:8788"
```

## Capabilities Matrix

| Capability | Embedded (`PuppetLinux`) | Remote (`service.Server`) | Notes |
| --- | :---: | :---: | --- |
| QR Login & Session Recovery | Yes | Yes | Auto-decoded QR URL + fallback data URI |
| Text / Image / File / URL / Contact / Location Send | Yes | Yes | Includes `FileBox` inline base64, UUID `Upload`/`Download`, and stream RPCs |
| Message Recall & Forward | Yes | Yes | Self-authored exact recall; type-checked forward |
| Contacts, Remarks & Tags | Yes | Yes | Read/list contacts, update alias/tags |
| Rooms, Topics, Announcements & Member Mgmt | Yes | Yes | Create, add/remove, topic, quit, QR code, announcement |
| Friend Search & Verification | Yes | Yes | Handle search, add friend, accept request |
| Self Profile / MiniProgram Send / Avatar Write | No (`ErrUnsupported`) | `Unimplemented` | Mapped cleanly to gRPC `codes.Unimplemented` |

## Protocol Buffers Workflow

Wire protocol schemas live under [proto/mm](proto/mm) and compile into [internal/protocol/pb](internal/protocol/pb):

```bash
make proto       # Regenerate *.pb.go deterministically
make proto-check # Verify committed *.pb.go matches proto/mm/*.proto
```

> Note: `google.golang.org/grpc` is intentionally pinned at `v1.45.0` to maintain compatibility with `github.com/wechaty/go-wechaty v0.4.15`.

## Security & Privacy Notes

- `StateDir` uses private `0700` directory permissions and `0600` AES-256-GCM encrypted credential/ticket storage.
- `internal/protocol/pbwire` enforces bounded decoding, strict descriptor wire-type/32-bit range validation, nesting caps, and deterministic serialization.
- `service.Server` authenticates every RPC via constant-time token comparison (`Wechaty <token>` or `:authority`), exempting only gRPC health checks, and caps blob memory with TTL eviction.

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE), [NOTICE](NOTICE), and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
