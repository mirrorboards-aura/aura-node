package simulation

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"

	atypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/audit/v1"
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

// providersMatching returns the providers that may bid on order: the attributes of the provider, with
// those that auditors signed, satisfy the requirements of the order, and its capabilities satisfy the
// resource requirements, the two checks of MsgCreateBid. Another provider would get ErrAttributeMismatch
// or ErrCapabilitiesMismatch, which a simulated bid must not meet.
func providersMatching(ctx sdk.Context, ks keepers.Keepers, order mtypes.Order, providers []ptypes.Provider) []ptypes.Provider {
	var matching []ptypes.Provider

	for _, provider := range providers {
		owner, err := sdk.AccAddressFromBech32(provider.Owner)
		if err != nil {
			continue
		}

		audited, _ := ks.Audit.GetProviderAttributes(ctx, owner)
		audited = append([]atypes.AuditedProvider{{Owner: provider.Owner, Attributes: provider.Attributes}}, audited...)

		if order.MatchRequirements(audited) && order.MatchResourcesRequirements(provider.Attributes) {
			matching = append(matching, provider)
		}
	}

	return matching
}
