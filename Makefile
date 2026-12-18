PROTO_DIR := proto/mm
PB_DIR := internal/protocol/pb
PROTO_FILES := $(sort $(wildcard $(PROTO_DIR)/*.proto))

.PHONY: proto proto-check vet lint test test-race build build-cross examples tidy clean

proto:
	protoc -I $(PROTO_DIR) --go_out=$(PB_DIR) --go_opt=paths=source_relative $(PROTO_FILES)

proto-check:
	@set -eu; out=$$(mktemp -d); trap 'rm -rf "$$out"' EXIT; \
	protoc -I $(PROTO_DIR) --go_out="$$out" --go_opt=paths=source_relative $(PROTO_FILES); \
	diff -ru $(PB_DIR) "$$out"

vet:
	CGO_ENABLED=0 go vet ./...

lint:
	golangci-lint run ./...

test:
	CGO_ENABLED=0 go test -count=1 ./...

test-race:
	go test -race -count=1 ./...

build:
	CGO_ENABLED=0 go build ./...

build-cross:
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build ./...
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./...
	GOOS=windows GOARCH=arm64 CGO_ENABLED=0 go build ./...

examples:
	CGO_ENABLED=0 go build ./examples/builtin-bot ./examples/service-server ./examples/service-client

tidy:
	go mod tidy

clean:
	rm -rf bin/
