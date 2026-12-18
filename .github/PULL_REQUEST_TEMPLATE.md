## Summary

<!-- Briefly describe what this PR changes and why. -->

## Checklist

- [ ] `make proto-check` passes (if `proto/mm/*.proto` was modified, `make proto` was run)
- [ ] `CGO_ENABLED=0 go vet ./...` passes
- [ ] `CGO_ENABLED=0 go test -count=1 ./...` passes
- [ ] `go test -race -count=1 ./...` passes
- [ ] `golangci-lint run ./...` passes
- [ ] Documentation updated (`README.md` / `README.zh-CN.md`) if applicable
