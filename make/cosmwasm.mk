.PHONY: build-contracts
build-contracts:
	mkdir -p $(AURA_DEVCACHE)/cosmwasm
	docker run --rm \
	  --platform linux/amd64 \
	  -v "$(ROOT_DIR)":/code \
	  -v "$(AURA_DEVCACHE)/cosmwasm/target":/target \
	  -v "$(AURA_DEVCACHE)/cosmwasm/artifacts":/code/artifacts \
	  --mount type=volume,source=registry_cache,target=/usr/local/cargo/registry \
	  $(COSMWASM_OPTIMIZER_IMAGE)
