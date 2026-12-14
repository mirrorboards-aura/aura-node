$(AURA_DEVCACHE):
	@echo "creating .cache dir structure..."
	mkdir -p $@
	mkdir -p $(AURA_DEVCACHE_BIN)
	mkdir -p $(AURA_DEVCACHE_LIB)
	mkdir -p $(AURA_DEVCACHE_INCLUDE)
	mkdir -p $(AURA_DEVCACHE_VERSIONS)
	mkdir -p $(AURA_DEVCACHE_NODE_MODULES)
	mkdir -p $(AURA_RUN_BIN)
cache: $(AURA_DEVCACHE)

$(GIT_CHGLOG_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "installing git-chglog $(GIT_CHGLOG_VERSION) ..."
	rm -f $(GIT_CHGLOG)
	GOBIN=$(AURA_DEVCACHE_BIN) go install github.com/git-chglog/git-chglog/cmd/git-chglog@$(GIT_CHGLOG_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(GIT_CHGLOG): $(GIT_CHGLOG_VERSION_FILE)

MOCKERY_MAJOR=$(shell $(SEMVER) get major $(MOCKERY_VERSION))
$(MOCKERY_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "installing mockery $(MOCKERY_VERSION) ..."
	rm -f $(MOCKERY)
	GOBIN=$(AURA_DEVCACHE_BIN) go install -ldflags '-s -w -X github.com/vektra/mockery/v$(MOCKERY_MAJOR)/pkg/config.SemVer=$(MOCKERY_VERSION)' github.com/vektra/mockery/v$(MOCKERY_MAJOR)@v$(MOCKERY_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(MOCKERY): $(MOCKERY_VERSION_FILE)

GOLANGCI_LINT_MAJOR=$(shell $(SEMVER) get major $(GOLANGCI_LINT_VERSION))
$(GOLANGCI_LINT_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "installing golangci-lint $(GOLANGCI_LINT_VERSION) ..."
	rm -f $(GOLANGCI_LINT)
	GOBIN=$(AURA_DEVCACHE_BIN) go install github.com/golangci/golangci-lint/v$(GOLANGCI_LINT_MAJOR)/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(GOLANGCI_LINT): $(GOLANGCI_LINT_VERSION_FILE)

$(CARGO_DENY_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "installing cargo-deny $(CARGO_DENY_VERSION) ..."
	rm -f $(CARGO_DENY)
	cargo install --locked --root $(AURA_DEVCACHE) cargo-deny@$(CARGO_DENY_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(CARGO_DENY): $(CARGO_DENY_VERSION_FILE)

$(STATIK_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "Installing statik $(STATIK_VERSION) ..."
	rm -f $(STATIK)
	GOBIN=$(AURA_DEVCACHE_BIN) $(GO) install github.com/rakyll/statik@$(STATIK_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(STATIK): $(STATIK_VERSION_FILE)

$(COSMOVISOR_VERSION_FILE): $(AURA_DEVCACHE)
	@echo "installing cosmovisor $(COSMOVISOR_VERSION) ..."
	rm -f $(COSMOVISOR)
	GOTOOLCHAIN=go1.25.9 GOBIN=$(AURA_DEVCACHE_BIN) $(GO) install cosmossdk.io/tools/cosmovisor/cmd/cosmovisor@$(COSMOVISOR_VERSION)
	rm -rf "$(dir $@)"
	mkdir -p "$(dir $@)"
	touch $@
$(COSMOVISOR): $(COSMOVISOR_VERSION_FILE)

cache-clean:
	rm -rf $(AURA_DEVCACHE)

$(AURA_DEVCACHE_LIB)/%:
	wget -q --show-progress https://github.com/CosmWasm/wasmvm/releases/download/$(WASMVM_VERSION)/$* -O $@
	@rm -f $(AURA_DEVCACHE_LIB)/.wasmvm_verified

$(AURA_DEVCACHE_LIB)/wasmvm_checksums.txt:
	wget -q --show-progress https://github.com/CosmWasm/wasmvm/releases/download/$(WASMVM_VERSION)/checksums.txt -O $@
	@rm -f $(AURA_DEVCACHE_LIB)/.wasmvm_verified

$(AURA_DEVCACHE_LIB)/.wasmvm_verified: $(patsubst %, $(AURA_DEVCACHE_LIB)/%,$(WASMVM_LIBS)) $(AURA_DEVCACHE_LIB)/wasmvm_checksums.txt
	cd $(AURA_DEVCACHE_LIB) && sha256sum -c --ignore-missing wasmvm_checksums.txt
	@touch $@

.PHONY: wasmvm-libs-verify
wasmvm-libs-verify:
	@$(MAKE) -s $(AURA_DEVCACHE_LIB)/.wasmvm_verified

.NOTPARALLEL: wasmvm-libs
.PHONY: wasmvm-libs
wasmvm-libs: $(AURA_DEVCACHE) $(patsubst %, $(AURA_DEVCACHE_LIB)/%,$(WASMVM_LIBS)) $(AURA_DEVCACHE_LIB)/wasmvm_checksums.txt wasmvm-libs-verify
