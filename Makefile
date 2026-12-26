APP := FrameTrail
OS := $(shell go env GOOS)
ARCH := $(shell go env GOARCH)
export GOFLAGS := -buildvcs=false

ifeq ($(OS),darwin)
export MACOSX_DEPLOYMENT_TARGET := 13.0
export CGO_ENABLED := 1
export CGO_CFLAGS := -O2 -g -mmacosx-version-min=13.0
export CGO_LDFLAGS := -O2 -g -mmacosx-version-min=13.0
TEST_FLAGS := -race
endif

.PHONY: build check run

build:
	go tool mygo build -skip-dmg -skip-installer
ifeq ($(OS),darwin)
	codesign --verify --deep --strict "build/darwin-$(ARCH)/$(APP).app"
endif

check:
	go mod verify
	go test $(TEST_FLAGS) ./...
	go tool mygo vet

run:
	go run .
