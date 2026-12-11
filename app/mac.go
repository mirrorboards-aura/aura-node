package app

import (
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	distrtypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"
	emodule "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	htypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/hold/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"

	sinktypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/sink/v1"
	bmemodule "github.com/mirrorboards-aura/aura-node/x/bme"
)

func ModuleAccountPerms() map[string][]string {
	return map[string][]string{
		authtypes.FeeCollectorName:     nil,
		bmemodule.ModuleName:           {authtypes.Burner, authtypes.Minter},
		emodule.ModuleName:             nil,
		sinktypes.ModuleName:           nil,
		htypes.ModuleName:              nil,
		identityv1.ModuleName:          {authtypes.Burner},
		servicev1.ModuleName:           nil,
		xs3v1.ModuleName:               nil,
		distrtypes.ModuleName:          nil,
		minttypes.ModuleName:           {authtypes.Minter},
		stakingtypes.BondedPoolName:    {authtypes.Burner, authtypes.Staking},
		stakingtypes.NotBondedPoolName: {authtypes.Burner, authtypes.Staking},
		govtypes.ModuleName:            {authtypes.Burner},
		ibctransfertypes.ModuleName:    {authtypes.Minter, authtypes.Burner},
	}
}

func ModuleAccountAddrs() map[string]bool {
	perms := ModuleAccountPerms()
	addrs := make(map[string]bool, len(perms))
	for k := range perms {
		addrs[authtypes.NewModuleAddress(k).String()] = true
	}
	return addrs
}
