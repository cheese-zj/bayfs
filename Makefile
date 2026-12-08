.PHONY: build test test-go test-tui vet tui install clean

BINARY := bin/agentdrive

build:
	go build -o $(BINARY) ./cmd/agentdrive

test: test-go test-tui

test-go:
	go test -v -race -timeout 30s ./...

test-tui:
	npm --prefix tui test

vet:
	go vet ./...

tui: build
	./$(BINARY) tui

install:
	go install ./cmd/agentdrive

clean:
	rm -rf bin/
