# Sparkplug Go — multi-module workspace (core, host, edge, config-server).
#
# Development targets use the committed go.work, so local changes to core are
# picked up without publishing a tag. `make verify` builds and tests every
# module in isolation (GOWORK=off) against the core version pinned in its
# go.mod, as a release would.

GO        ?= go
BUILD_DIR ?= build
DATA_DIR  ?= data
MODULES   := core host edge config-server
LDFLAGS   := -ldflags "-s -w"
IMAGE     ?= sparkplug-host:latest
WEB_DIST  := host/adapters/primary/web/dist

.PHONY: all build build-host build-edge build-config-server run run-edge run-config-server \
        test test-race verify fmt fmt-check vet deps tidy clean install docker-build docker-run \
        build-web web-dev web-check

all: build

build: build-host build-edge build-config-server

build-host:
	@mkdir -p $(BUILD_DIR)
	cd host && $(GO) build $(LDFLAGS) -o ../$(BUILD_DIR)/sparkplug-host ./cmd/sparkplug-host

build-edge:
	@mkdir -p $(BUILD_DIR)
	cd edge && $(GO) build $(LDFLAGS) -o ../$(BUILD_DIR)/edge-node ./cmd/edge-node

build-config-server:
	@mkdir -p $(BUILD_DIR)
	cd config-server && $(GO) build $(LDFLAGS) -o ../$(BUILD_DIR)/config-server ./cmd/config-server

# Web console (web/, pnpm). build-web compiles the SPA and copies it into the
# host's embed directory; build-host then serves it from the binary. Without
# it the host serves the API and a placeholder page. Build with -tags noweb
# to leave the console out entirely.
build-web:
	cd web && pnpm install --frozen-lockfile && pnpm build
	find $(WEB_DIST) -mindepth 1 ! -name README.md -delete
	cp -R web/dist/. $(WEB_DIST)/

# Vite dev server on :5173, proxying /api and /ws to a host on :8080.
web-dev:
	cd web && pnpm dev

web-check:
	cd web && pnpm lint && pnpm typecheck && pnpm test

# The binaries read config/config.yaml from the working directory (copy
# config/config.example.yaml) or the file named by SPARKPLUG_CONFIG_FILE.
run: build-host
	@mkdir -p $(DATA_DIR)
	./$(BUILD_DIR)/sparkplug-host

run-edge: build-edge
	@mkdir -p $(DATA_DIR)
	./$(BUILD_DIR)/edge-node

run-config-server: build-config-server
	@mkdir -p $(DATA_DIR)
	./$(BUILD_DIR)/config-server

# Workspace tests (local core).
test:
	@for mod in $(MODULES); do \
		echo "--- test $$mod (workspace) ---"; \
		(cd $$mod && $(GO) test ./...) || exit 1; \
	done

test-race:
	@for mod in $(MODULES); do \
		echo "--- test -race $$mod (workspace) ---"; \
		(cd $$mod && $(GO) test -race ./...) || exit 1; \
	done

# Release validation: each module against its declared dependencies.
verify:
	@for mod in $(MODULES); do \
		echo "--- verify $$mod (GOWORK=off) ---"; \
		(cd $$mod && GOWORK=off $(GO) mod verify && GOWORK=off $(GO) build ./... && \
		 GOWORK=off $(GO) vet ./... && GOWORK=off $(GO) test ./...) || exit 1; \
	done

fmt:
	gofmt -w $(MODULES)

fmt-check:
	@out=$$(gofmt -l $(MODULES)); if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

vet:
	@for mod in $(MODULES); do (cd $$mod && $(GO) vet ./...) || exit 1; done

deps:
	@for mod in $(MODULES); do (cd $$mod && GOWORK=off $(GO) mod download) || exit 1; done

tidy:
	@for mod in $(MODULES); do (cd $$mod && GOWORK=off $(GO) mod tidy) || exit 1; done

clean:
	rm -rf ./$(BUILD_DIR)

install: build-host
	@mkdir -p $(HOME)/bin $(HOME)/.config/sparkplug-host
	cp $(BUILD_DIR)/sparkplug-host $(HOME)/bin/
	cp -n config/config.example.yaml $(HOME)/.config/sparkplug-host/config.yaml 2>/dev/null || true

docker-build:
	docker build -t $(IMAGE) .

docker-run: docker-build
	@mkdir -p $(DATA_DIR)
	docker run --rm -p 8080:8080 -v $(PWD)/$(DATA_DIR):/app/data \
		-e SPARKPLUG_MQTT_BROKER_URL=$${SPARKPLUG_MQTT_BROKER_URL:-tcp://host.docker.internal:1883} $(IMAGE)
