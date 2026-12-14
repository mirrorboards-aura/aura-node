SUBLINTERS = unused \
			misspell \
			gofmt \
			gocritic \
			goconst \
			ineffassign \
			unparam \
			staticcheck \
			revive \
			gosec \
			exportloopref \
			prealloc
# TODO: ^ gochecknoglobals

.PHONY: lint-go
lint-go: $(GOLANGCI_LINT)
	$(GOLANGCI_LINT_RUN) ./... --issues-exit-code=0 --timeout=10m

.PHONY: lint-go-%
lint-go-%: $(GOLANGCI_LINT)
	$(LINT) $*

# The security advisories of the CosmWasm contracts (deny.toml): a vulnerable, unmaintained or
# yanked crate in Cargo.lock fails, unless deny.toml ignores it with a reason.
.PHONY: lint-rust
lint-rust: $(CARGO_DENY)
	$(CARGO_DENY) --locked check advisories

.PHONY: lint-shell
lint-shell:
	docker run --rm \
	--volume ${PWD}:/shellcheck \
	--entrypoint sh \
	koalaman/shellcheck-alpine:stable \
	-x /shellcheck/script/shellcheck.sh

