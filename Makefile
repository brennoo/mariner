# Default target
.PHONY: all
all: fmt build

# Build the project
.PHONY: build
build: ## Build the project
	go build -o build/mariner ./cmd/mariner

# Run gofumpt for formatting the code
.PHONY: fmt
fmt: ## Format the code using gofumpt
	gofumpt -w .

# Run golangci-lint for linting
.PHONY: lint
lint: ## Run golangci-lint
	golangci-lint run

# Install golangci-lint and gofumpt if not already installed
.PHONY: install-tools
install-tools: ## Install required tools if they are not already installed
	@if ! command -v golangci-lint &> /dev/null; then \
		echo "Installing golangci-lint..."; \
		GO111MODULE=on go get github.com/golangci/golangci-lint/cmd/golangci-lint; \
	else \
		echo "golangci-lint is already installed"; \
	fi
	@if ! command -v gofumpt &> /dev/null; then \
		echo "Installing gofumpt..."; \
		GO111MODULE=on go get mvdan.cc/gofumpt; \
	else \
		echo "gofumpt is already installed"; \
	fi

# Clean the build directory
.PHONY: clean
clean: ## Remove the build directory
	rm -rf build

# Run tests
.PHONY: test
test: ## Run all tests
	go test ./...

# Help command
.PHONY: help
help: ## Show this help
	@echo "Makefile for Mariner project"
	@echo "Usage: make <target>"
	@echo
	@echo "Targets:"
	@echo "  build        Build the project"
	@echo "  fmt          Format the code using gofumpt"
	@echo "  lint         Run golangci-lint"
	@echo "  install-tools Install required tools (golangci-lint, gofumpt)"
	@echo "  clean        Clean the build directory"
	@echo "  test         Run tests"

