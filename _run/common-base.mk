include $(abspath $(CURDIR)/../../make/init.mk)

ifeq ($(AKASH_RUN_NAME),)
$(error "AKASH_RUN_NAME is not set")
endif

ifeq ($(AKASH_RUN_DIR),)
$(error "AKASH_RUN_DIR is not set")
endif

ifneq ($(AURA_HOME),)
ifneq ($(DIRENV_FILE),$(CURDIR)/.envrc)
$(error "AURA_HOME is set by the upper dir (probably in ~/.bashrc|~/.zshrc), \
but direnv does not seem to be configured. \
Ensure direnv is installed and hooked to your shell profile. Refer to the documentation for details. \
")
endif
else
$(error "AURA_HOME is not set")
endif

.PHONY: aura
aura:
ifneq ($(SKIP_BUILD), true)
	make -C $(AKASH_ROOT) aura
	make -C $(AKASH_ROOT) docker-image
endif

.PHONY: bins
bins: aura
