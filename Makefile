BINARY := wt-suggest
PREFIX ?= $(HOME)/.local/bin
VERSION ?= 0.1.0

.PHONY: build test install uninstall clean

build:
	go build -ldflags="-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/wt-suggest

test:
	go test -v -race ./...

install: build
	install -d $(PREFIX)
	install -m 755 $(BINARY) $(PREFIX)/$(BINARY)

uninstall:
	rm -f $(PREFIX)/$(BINARY)

clean:
	rm -f $(BINARY)
