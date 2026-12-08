.PHONY: build test vet install clean

BINARY := bin/agentdrive

build:
	go build -o $(BINARY) ./cmd/agentdrive

test:
	go test -v -race ./...

vet:
	go vet ./...

install:
	go install ./cmd/agentdrive

clean:
	rm -rf bin/
