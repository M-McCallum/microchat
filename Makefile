VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install run test lint clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o microchat .

install:
	CGO_ENABLED=0 go install -trimpath -ldflags "$(LDFLAGS)" .

run:
	go run .

test:
	go test ./...

lint:
	go vet ./...

clean:
	rm -f microchat
