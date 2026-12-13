GON_CONFIGFILE           ?= gon.json

GORELEASER_VERBOSE       ?= false
GORELEASER_IMAGE         := ghcr.io/goreleaser/goreleaser-cross:$(GOTOOLCHAIN_SEMVER)
GORELEASER_RELEASE       ?= false
GORELEASER_MOUNT_CONFIG  ?= false
GORELEASER_SKIP          := $(subst $(COMMA),$(SPACE),$(GORELEASER_SKIP))
RELEASE_DOCKER_IMAGE     ?= ghcr.io/mirrorboards-aura/aura-node
#GORELEASER_MOD_MOUNT     ?= $(shell git config --get remote.origin.url | sed -r 's/.*(\@|\/\/)(.*)(\:|\/)([^:\/]*)\/([^\/\.]*)\.git/\2\/\4\/\5/' | tr -d '\n')
GORELEASER_MOD_MOUNT     ?= $(shell cat $(ROOT_DIR)/.github/repo | tr -d '\n')

RELEASE_DOCKER_IMAGE     ?= ghcr.io/mirrorboards-aura/aura-node

# The container reads the Go modules from the host module cache ($(GOPATH)/pkg/mod, mounted below), which
# `make` expects to be filled already: locally by a normal build, in CI by the private-modules action. The
# container holds no credential for the private modules. GOPRIVATE keeps their paths away from the module proxy
# and the checksum database; one missing from the cache fails, because git in the container cannot fetch it.
GORELEASER_GOPRIVATE     ?= github.com/mirrorboards-aura/*

GORELEASER_GOWORK        := $(GOWORK)

ifneq ($(GOWORK), off)
	GORELEASER_GOWORK    := /go/src/$(GORELEASER_MOD_MOUNT)/go.work
endif

ifneq (,$(GORELEASER_SKIP))
	GORELEASER_SKIP := --skip=$(subst $(SPACE),$(COMMA),$(strip $(GORELEASER_SKIP)))
endif

ifeq ($(GORELEASER_MOUNT_CONFIG),true)
	GORELEASER_IMAGE := -v $(HOME)/.docker/config.json:/root/.docker/config.json $(GORELEASER_IMAGE)
endif

.PHONY: bins
bins: $(AURA)

.PHONY: build
build: wasmvm-libs
	$(GO_BUILD) -a $(BUILD_FLAGS) ./...

.PHONY: $(AURA)
$(AURA): wasmvm-libs
	$(GO_BUILD) -v $(BUILD_FLAGS) -o $@ ./cmd/aura

.PHONY: aura
aura: $(AURA)

.PHONY: aura_docgen
aura_docgen: $(AURA_DEVCACHE)
	$(GO_BUILD) $(BUILD_FLAGS) -o $(AURA_DEVCACHE_BIN)/aura_docgen ./docgen

.PHONY: install
install: wasmvm-libs
	@echo installing aura
	$(GO) install $(BUILD_FLAGS) ./cmd/aura

.PHONY: image-minikube
image-minikube:
	eval $$(minikube docker-env) && docker-image

GORELEASER_ARGS := --clean

ifeq (,$(findstring release,$(BUILDOPTS)))
	GORELEASER_ARGS += --skip=publish,validate --snapshot
	GITHUB_TOKEN=
endif

ifneq (,$(findstring verbose,$(BUILDOPTS)))
	GORELEASER_ARGS += --verbose
endif

.PHONY: goreleaser
goreleaser: wasmvm-libs build-contracts
	docker run \
		--rm \
		-e MOD="$(GOMOD)" \
		-e STABLE=$(IS_STABLE) \
		-e BUILD_TAGS="$(GORELEASER_TAGS)" \
		-e BUILD_LDFLAGS="$(GORELEASER_LDFLAGS)" \
		-e BUILDMODE="$(BUILDMODE)" \
		-e GITHUB_TOKEN="$(GITHUB_TOKEN)" \
		-e GORELEASER_CURRENT_TAG="$(RELEASE_TAG)" \
		-e DOCKER_IMAGE=$(RELEASE_DOCKER_IMAGE) \
		-e GOTOOLCHAIN="$(GOTOOLCHAIN)" \
		-e GOWORK="$(GORELEASER_GOWORK)" \
		-e GITHUB_TOKEN="$(GITHUB_TOKEN)" \
		-e GOPATH=/go \
		-e GOPRIVATE="$(GORELEASER_GOPRIVATE)" \
		-v /var/run/docker.sock:/var/run/docker.sock \
		-v $(GOPATH):/go \
		-v $(AURA_ROOT):/go/src/$(GORELEASER_MOD_MOUNT) \
		-w /go/src/$(GORELEASER_MOD_MOUNT) \
		$(GORELEASER_IMAGE) \
		-f "$(GORELEASER_CONFIG)" \
		release \
		$(GORELEASER_ARGS)

.PHONY: docker-image
docker-image: GORELEASER_CONFIG=.goreleaser-docker.yaml
docker-image: goreleaser

.PHONY: gen-changelog
gen-changelog: $(GIT_CHGLOG)
	@echo "generating changelog to .cache/changelog"
	./script/genchangelog.sh "$(RELEASE_TAG)" .cache/changelog.md

.PHONY: release
release: GORELEASER_CONFIG=.goreleaser.yaml
release: GORELEASER_ARGS:=$(GORELEASER_ARGS) --release-notes=.cache/changelog.md
release: gen-changelog goreleaser
