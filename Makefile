.PHONY: build build-tui build-all test test-go test-tui test-tui-native vet tui install clean

BINARY := bin/agentdrive
TUI_BINARY := bin/agentdrive-tui
VERSION ?= $(shell v=`git describe --tags --always --dirty 2>/dev/null`; if [ -n "$$v" ]; then printf '%s' "$$v" | sed 's/^v//'; else printf 'dev'; fi)
LDFLAGS := -s -w -X github.com/cheese-zj/agentdrive/internal/cli.Version=$(VERSION)
INSTALL_DIR ?= $(if $(GOBIN),$(GOBIN),$(HOME)/.local/bin)

build:
	mkdir -p bin
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/agentdrive

build-tui:
	mkdir -p bin
	npm --prefix tui run build

build-all: build build-tui

test: test-go test-tui

test-go:
	go test -v -race -timeout 30s ./...

test-tui:
	npm --prefix tui test

test-tui-native: build-all
	test -x $(TUI_BINARY)
	ls -lh $(TUI_BINARY)

vet:
	go vet ./...

tui: build-all
	./$(BINARY) tui

install: build-all
	mkdir -p "$(INSTALL_DIR)"
	install -m 0755 $(BINARY) "$(INSTALL_DIR)/agentdrive"
	install -m 0755 $(TUI_BINARY) "$(INSTALL_DIR)/agentdrive-tui"
	@echo "Installed agentdrive and agentdrive-tui to $(INSTALL_DIR)"
	@case ":$$PATH:" in \
		*":$(INSTALL_DIR):"*) ;; \
		*) echo "Add $(INSTALL_DIR) to your PATH:"; echo "  export PATH=\"$(INSTALL_DIR):\$$PATH\"" ;; \
	esac

clean:
	rm -rf bin/
