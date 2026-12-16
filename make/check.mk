# The whole local gate while CI is down: every lint, then the tests.
.PHONY: check
check: lint test

.PHONY: lint
lint: lint-go lint-rust lint-shell
