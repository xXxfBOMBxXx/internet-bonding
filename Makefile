VERSION ?= dev

.PHONY: test build windows debian release

test:
	go test ./...
	go vet ./...

build:
	mkdir -p dist
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o dist/internet-bonding ./cmd/bonding

windows:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o dist/internet-bonding-windows-amd64.exe ./cmd/bonding

debian:
	sh ./scripts/build-deb.sh $(VERSION) amd64

release:
	sh ./scripts/build-release.sh $(VERSION)
