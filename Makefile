# Makefile for Sparkplug Host Application

# Variables
BINARY_NAME=sparkplug-host
GO=go
BUILD_DIR=build
CONFIG_DIR=config
DATA_DIR=data

# Build settings
LDFLAGS=-ldflags "-s -w"

.PHONY: all build clean run install test deps docker-build docker-run

all: clean build

build:
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	@cd host && GOWORK=off $(GO) build $(LDFLAGS) -o ../$(BUILD_DIR)/$(BINARY_NAME) ./cmd/sparkplug-host

clean:
	@echo "Cleaning..."
	@rm -rf $(BUILD_DIR)

run: build
	@echo "Running $(BINARY_NAME)..."
	@mkdir -p $(DATA_DIR)
	@cd $(BUILD_DIR) && ./$(BINARY_NAME)

install: build
	@echo "Installing $(BINARY_NAME)..."
	@mkdir -p $(HOME)/bin
	@cp $(BUILD_DIR)/$(BINARY_NAME) $(HOME)/bin/
	@mkdir -p $(HOME)/.config/$(BINARY_NAME)
	@cp -n $(CONFIG_DIR)/config.yaml $(HOME)/.config/$(BINARY_NAME)/ 2>/dev/null || true
	@echo "Installation complete! The binary is in $(HOME)/bin/$(BINARY_NAME)"

test:
	@echo "Running tests..."
	@for mod in core host edge config-server; do \
		echo "--- testing $$mod ---"; \
		(cd $$mod && GOWORK=off $(GO) test -v ./...) || exit 1; \
	done

deps:
	@echo "Installing dependencies..."
	@for mod in core host edge config-server; do \
		echo "--- $$mod ---"; \
		(cd $$mod && GOWORK=off $(GO) mod tidy && GOWORK=off $(GO) mod download) || exit 1; \
	done

# Docker
docker-build:
	@echo "Building Docker image..."
	@docker build -t sparkplug-host:latest .

docker-run: docker-build
	@echo "Running Docker container..."
	@docker run -p 8080:8080 -v $(PWD)/$(CONFIG_DIR):/app/config -v $(PWD)/$(DATA_DIR):/app/data sparkplug-host:latest