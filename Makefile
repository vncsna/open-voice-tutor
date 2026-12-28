BINARY ?= voice-tutor
GO ?= go

.PHONY: build run run-cli test test-race vet install clean

build:
	@CGO_ENABLED=0 $(GO) build -trimpath -ldflags="-s -w" -o $(BINARY) .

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
