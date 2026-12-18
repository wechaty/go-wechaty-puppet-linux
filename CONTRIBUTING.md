# Contributing to go-wechaty-puppet-linux

Thank you for considering contributing to `go-wechaty-puppet-linux`!

## Development Requirements

- Go `1.23+` (`CGO_ENABLED=0` compatible across all packages)
- `protoc` + `protoc-gen-go` (`v1.36.12`) when modifying `proto/mm/*.proto`
- `golangci-lint` `v2.14.0+`

## Workflow

1. Fork and create a feature or fix branch from `main`.
2. If you edit any schema under `proto/mm/`, regenerate the Go bindings and verify determinism:
   ```bash
   make proto
   make proto-check
   ```
3. Run the verification suite locally before opening a pull request:
   ```bash
   make vet
   make lint
   make test
   make test-race
   make build
   make examples
   ```
4. Note that `google.golang.org/grpc` is pinned at `v1.45.0` to preserve compatibility with `github.com/wechaty/go-wechaty v0.4.15`.
5. Keep any secret persistence encrypted at rest (`0700` directories, `0600` key/credential files) and preserve all size/bounds checks in `internal/protocol/pbwire` and `service/`.
6. Ensure new exported APIs have concise Go doc comments and update `README.md` / `README.zh-CN.md` if behavior or configuration changes.
