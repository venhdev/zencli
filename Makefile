VERSION ?= dev
BINARY ?= bin/zencli

.PHONY: build test vet fmt cross clean

build:
	mkdir -p $(dir $(BINARY))
	go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/zencli

test:
	go test -count=1 ./...

vet:
	go vet ./...

fmt:
	@test -z "$$(gofmt -l cmd internal)" || (echo "gofmt needed:"; gofmt -l cmd internal; exit 1)

cross:
	bash scripts/build-release.sh

clean:
	rm -rf bin dist
