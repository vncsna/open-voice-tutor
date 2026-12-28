BINARY ?= voice-tutor
GO ?= go
CGO_ENABLED ?= 1

.PHONY: build run run-cli release-build test test-race vet install clean

build:
	@CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags="-s -w" -o $(BINARY) .

release-build:
	@./scripts/build-release.sh

run: build
	@./$(BINARY) $(ARGS)

run-cli: build
	@./$(BINARY) --cli $(ARGS)

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

install: build
	install -Dm755 $(BINARY) $(HOME)/.local/bin/$(BINARY)

clean:
	rm -f $(BINARY)
