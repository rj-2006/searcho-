BINARY_NAME=searcho
BUILD_DIR=bin
MAIN_PATH=./cmd/searcho

.PHONY: all build clean test vet fmt install help

all: build

build:
	@echo "Building $(BINARY_NAME)..."
	@mkdir -p $(BUILD_DIR)
	@go build -o $(BUILD_DIR)/$(BINARY_NAME) $(MAIN_PATH)
	@echo "Build complete: $(BUILD_DIR)/$(BINARY_NAME)"

test:
	@go test ./...

vet:
	@go vet ./...

fmt:
	@go fmt ./...

install: build
	@go install $(MAIN_PATH)

clean:
	@rm -rf $(BUILD_DIR)
	@go clean

help:
	@echo "make build | test | vet | fmt | install | clean"
