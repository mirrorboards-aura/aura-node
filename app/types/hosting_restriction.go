package types

import (
	"context"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// HostingAccounts is the part of the identity keeper that the send restriction of the hosting account
// asks (ID-73).
type HostingAccounts interface {
	IsHostingAccount(ctx context.Context, addr sdk.AccAddress) (bool, error)
}

// Denominations are the two denominations that the hosting account accepts (ID-73): settlement_denom of
// the pricing module (PR-4) and the staking denomination, which MsgMintACT needs.
type Denominations interface {
	SettlementDenom(ctx context.Context) (string, error)
	BondDenom(ctx context.Context) (string, error)
}

// HostingRestriction is the send restriction of x/bank that lets a hosting account receive only
// settlement_denom and the staking denomination (ID-73). The identity module does not know the
// denominations (ID-40), so the node keeps the rule: a stranger cannot send dust of another denomination
// that would raise the cost of the measure of the spending of the account (budgets.typ BU-30, ID-36), or
// funds that would stay without an owner when the identity is deleted. An IBC transfer of another
// denomination fails on receipt, and the transfer module refunds its sender.
type HostingRestriction struct {
	accounts HostingAccounts
	denoms   Denominations
}

// NewHostingRestriction returns the send restriction of the hosting account.
func NewHostingRestriction(accounts HostingAccounts, denoms Denominations) HostingRestriction {
	return HostingRestriction{accounts: accounts, denoms: denoms}
}

// SendRestriction fails with ErrDenomNotAccepted when to is a hosting account and amt holds a coin of
// another denomination than the two. It runs for every bank send, so its lookups charge no gas, and it
// reads one entry of the index of hosting accounts before anything else.
func (r HostingRestriction) SendRestriction(ctx context.Context, _, to sdk.AccAddress, amt sdk.Coins) (sdk.AccAddress, error) {
	if amt.IsZero() {
		return to, nil
	}

	free := sdk.UnwrapSDKContext(ctx).WithGasMeter(storetypes.NewInfiniteGasMeter())

	hosting, err := r.accounts.IsHostingAccount(free, to)
	if err != nil || !hosting {
		return to, err
	}

	settlement, err := r.denoms.SettlementDenom(free)
	if err != nil {
		return nil, err
	}

	bond, err := r.denoms.BondDenom(free)
	if err != nil {
		return nil, err
	}

	for _, coin := range amt {
		if coin.Denom != settlement && coin.Denom != bond {
			return nil, errorsmod.Wrapf(identityv1.ErrDenomNotAccepted, "the hosting account %s accepts only %s and %s, not %s", to, settlement, bond, coin.Denom)
		}
	}

	return to, nil
}

// hostingDenominations reads settlement_denom from the budget keeper, which reads it from the pricing
// params (BU-5), and the staking denomination from the staking keeper.
type hostingDenominations struct {
	budget interface {
		SettlementDenom(ctx context.Context) (string, error)
	}
	staking interface {
		BondDenom(ctx context.Context) (string, error)
	}
}

func (d hostingDenominations) SettlementDenom(ctx context.Context) (string, error) {
	return d.budget.SettlementDenom(ctx)
}

func (d hostingDenominations) BondDenom(ctx context.Context) (string, error) {
	return d.staking.BondDenom(ctx)
}
