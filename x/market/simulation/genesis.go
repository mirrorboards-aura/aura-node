package simulation

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
)

var minDeposit, _ = dtypes.DefaultParams().MinDepositFor("uakt")

// RandomizedGenState generates a random GenesisState for supply
func RandomizedGenState(simState *module.SimulationState) {
	marketGenesis := &mvbeta.GenesisState{
		Params: mvbeta.Params{
			BidMinDeposit:        minDeposit,
			BidMinDeposits:       sdk.NewCoins(mvbeta.DefaultBidMinDeposit, mvbeta.DefaultBidMinDepositACT),
			OrderMaxBids:         20,
			MinReclamationWindow: mvbeta.DefaultMinReclamationWindow,
			MaxReclamationWindow: mvbeta.DefaultMaxReclamationWindow,
		},
	}

	simState.GenState[mv1.ModuleName] = simState.Cdc.MustMarshalJSON(marketGenesis)
}
