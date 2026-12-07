package simulation

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"

	ptypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/provider/v1beta4"

	keepers "github.com/mirrorboards-aura/aura-node/x/market/handler"
)

func getOrdersWithState(ctx sdk.Context, ks keepers.Keepers, state mtypes.Order_State) mtypes.Orders {
	var orders mtypes.Orders

	ks.Market.WithOrders(ctx, func(order mtypes.Order) bool {
		if order.State == state {
			orders = append(orders, order)
		}

		return false
	})

	return orders
}

func getProviders(ctx sdk.Context, ks keepers.Keepers) []ptypes.Provider {
	var providers []ptypes.Provider

	ks.Provider.WithProviders(ctx, func(provider ptypes.Provider) bool {
		providers = append(providers, provider)

		return false
	})

	return providers
}
