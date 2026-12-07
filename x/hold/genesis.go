package hold

import (
	types "github.com/mirrorboards-aura/aura-chain-sdk/go/node/hold/v1"
)

// ValidateGenesis does validation check of the Genesis and return error incase of failure
func ValidateGenesis(data *types.GenesisState) error {
	return data.Validate()
}

// DefaultGenesisState returns the default genesis state of the hold module.
func DefaultGenesisState() *types.GenesisState {
	return types.DefaultGenesisState()
}
