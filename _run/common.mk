OPTIONS ?=

SKIP_BUILD := false

# check for nostrip option
ifneq (,$(findstring nobuild,$(OPTIONS)))
	SKIP_BUILD := true
endif

include ../common-base.mk

# https://stackoverflow.com/a/7531247
# https://www.gnu.org/software/make/manual/make.html#Flavors
null  := 
space := $(null) #
comma := ,

export AURA_KEYRING_BACKEND    = test
export AURA_GAS_ADJUSTMENT     = 2
export AURA_CHAIN_ID           = local
export AURA_YES                = true
export AURA_GAS_PRICES         = 0.025uakt
export AURA_GAS                = auto
export AURA_NODE               = http://localhost:26657

AKASH_INIT                     := $(AKASH_RUN_DIR)/.akash-init

MNEMONIC=wild random elephant refuse clock effort menu barely broccoli team mind magnet pretty fashion fame category turtle rug exclude card view civil purity powder
export MNEMONIC

KEY_OPTS     := --keyring-backend=$(AURA_KEYRING_BACKEND)

CHAIN_MIN_DEPOSIT        := 10000000000000
CHAIN_ACCOUNT_DEPOSIT    := $(shell echo $$(($(CHAIN_MIN_DEPOSIT) * 10)))
CHAIN_VALIDATOR_DELEGATE := $(shell echo $$(($(CHAIN_MIN_DEPOSIT) / 2)))
CHAIN_TOKEN_DENOM        := uakt

KEY_NAMES := main provider validator other

MULTISIG_KEY     := msig
MULTISIG_SIGNERS := main other

GENESIS_ACCOUNTS := $(KEY_NAMES) $(MULTISIG_KEY)

CLIENT_CERTS := main validator other
SERVER_CERTS := provider

.PHONY: init
init: bins akash-init

$(AP_RUN_DIR):
	mkdir -p $@

$(AURA_HOME):
	mkdir -p $@

$(AKASH_INIT): $(AURA_HOME) node-init
	touch $@

.INTERMEDIATE: akash-init
akash-init: $(AKASH_INIT)

.NOTPARALLEL: node-init
node-init: export KEYS=$(KEY_NAMES)
node-init:
	../init.sh

#.INTERMEDIATE: node-init-genesis-certs
#node-init-genesis-certs: $(patsubst %,node-init-genesis-client-cert-%,$(CLIENT_CERTS)) $(patsubst %,node-init-genesis-server-cert-%,$(SERVER_CERTS))
#
#.INTERMEDIATE: $(patsubst %,node-init-genesis-client-cert-%,$(CLIENT_CERTS))
#node-init-genesis-client-cert-%:
#	$(AURA) tx cert generate client --from=$*
#	$(AURA) tx cert publish client --to-genesis=true --from=$*
#
#.INTERMEDIATE: $(patsubst %,node-init-genesis-server-cert-%,$(SERVER_CERTS))
#node-init-genesis-server-cert-%:
#	$(AURA) tx cert generate server localhost akash-provider.localhost --from=$*
#	$(AURA) tx cert publish server --to-genesis=true --from=$*
#
#.INTERMEDIATE: node-init-genesis-accounts
#node-init-genesis-accounts: $(patsubst %,node-init-genesis-account-%,$(GENESIS_ACCOUNTS))
#	$(AURA) genesis validate
#
#.INTERMEDIATE: $(patsubst %,node-init-genesis-account-%,$(GENESIS_ACCOUNTS))
#node-init-genesis-account-%:
#	$(AURA) genesis add-account \
#		"$(shell $(AURA) $(KEY_OPTS) keys show "$(@:node-init-genesis-account-%=%)" -a)" \
#		"$(CHAIN_MIN_DEPOSIT)$(CHAIN_TOKEN_DENOM)"

.PHONY: node-run
node-run:
	docker compose up
	#$(AURA) start --trace=true

.PHONY: node-status
node-status:
	$(AURA) status

.PHONY: rest-server-run
rest-server-run:
	$(AURA) rest-server

.PHONY: clean
clean: clean-$(AKASH_RUN_NAME)
	rm -rf "$(AKASH_RUN)/$(AKASH_RUN_NAME)"

.PHONY: rosetta-run
rosetta-run:
	$(AURA) rosetta --addr localhost:8080 --grpc localhost:9090 --network=$(AURA_CHAIN_ID) --blockchain=akash
