package types

import (
	"context"
	"errors"

	errorsmod "cosmossdk.io/errors"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	ibctransfertypes "github.com/cosmos/ibc-go/v10/modules/apps/transfer/types"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// HostingAccounts is the part of the identity keeper that the send restriction of the hosting account
// asks (ID-73).
type HostingAccounts interface {
	IdentityByHostingAccount(ctx context.Context, addr sdk.AccAddress) (identityv1.Identity, error)
}

// Denominations are the two denominations that the hosting account holds (ID-73): settlement_denom of
// the pricing module (PR-4) and the staking denomination, which MsgMintACT needs.
type Denominations interface {
	SettlementDenom(ctx context.Context) (string, error)
	BondDenom(ctx context.Context) (string, error)
}

// ModuleAccounts is the part of x/auth that tells a module account from another account.
type ModuleAccounts interface {
	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
}

// HostingRestriction is the send restriction of x/bank for the hosting account (ID-73). The identity
// module does not know the denominations (ID-40), so the node keeps the rule:
//   - a transfer to a hosting account from an account that is no module account, and from the IBC
//     transfer module, which delivers IBC receives, brings only settlement_denom and the staking
//     denomination (ErrDenomNotAccepted), and nothing to the account of a tombstone
//     (ErrIdentityDeleted); a refused IBC receive is refunded to its sender;
//   - a payout from any other module account always arrives, also to a tombstone, since a refusal in a
//     BeginBlocker or an EndBlocker would halt the chain, e.g. rewards to a withdraw address that a
//     stranger pointed at a hosting account (MsgSetWithdrawAddress);
//   - a hosting account, alive or a tombstone, sends no other denomination, so that the foreign coins
//     that arrived by a payout or before the identity existed stay and the measure of the spending
//     reads two balances only (budgets.typ BU-30, ID-36).
type HostingRestriction struct {
	accounts HostingAccounts
	denoms   Denominations
	auth     ModuleAccounts
	transfer sdk.AccAddress
}

// NewHostingRestriction returns the send restriction of the hosting account.
func NewHostingRestriction(accounts HostingAccounts, denoms Denominations, auth ModuleAccounts) HostingRestriction {
	return HostingRestriction{accounts: accounts, denoms: denoms, auth: auth, transfer: authtypes.NewModuleAddress(ibctransfertypes.ModuleName)}
}

// SendRestriction applies the rules of HostingRestriction. It runs for every bank send, in a
// BeginBlocker and an EndBlocker too, so its lookups charge no gas, as in x/hold: the cost of a send must
// not depend on its recipient, and a payout of a module there has no gas meter to charge. It reads the
// entry 0x0F of the sender and of the recipient before anything else; the account of a module is read
// only for a send to a hosting account.
func (r HostingRestriction) SendRestriction(ctx context.Context, from, to sdk.AccAddress, amt sdk.Coins) (sdk.AccAddress, error) {
	if amt.IsZero() {
		return to, nil
	}

	free := sdk.UnwrapSDKContext(ctx).WithGasMeter(storetypes.NewInfiniteGasMeter())

	sender, err := r.hostingAccount(free, from)
	if err != nil {
		return nil, err
	}

	if sender != nil {
		if err := r.acceptDenominations(free, from, amt); err != nil {
			return nil, err
		}
	}

	recipient, err := r.hostingAccount(free, to)
	if err != nil || recipient == nil {
		return to, err
	}

	if !from.Equals(r.transfer) {
		if _, ok := r.auth.GetAccount(free, from).(sdk.ModuleAccountI); ok {
			return to, nil
		}
	}

	if recipient.Status == identityv1.IdentityStatus_IDENTITY_STATUS_DELETED {
		return nil, errorsmod.Wrapf(identityv1.ErrIdentityDeleted, "the hosting account %s belongs to the deleted identity %d", to, recipient.Id)
	}

	return to, r.acceptDenominations(free, to, amt)
}

// hostingAccount returns the identity whose hosting account addr is, a tombstone included, or nil for
// any other address.
func (r HostingRestriction) hostingAccount(ctx context.Context, addr sdk.AccAddress) (*identityv1.Identity, error) {
	identity, err := r.accounts.IdentityByHostingAccount(ctx, addr)
	if errors.Is(err, identityv1.ErrIdentityNotFound) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	return &identity, nil
}

// acceptDenominations refuses a coin of a denomination other than the two of the hosting account.
func (r HostingRestriction) acceptDenominations(ctx context.Context, account sdk.AccAddress, amt sdk.Coins) error {
	settlement, err := r.denoms.SettlementDenom(ctx)
	if err != nil {
		return err
	}

	bond, err := r.denoms.BondDenom(ctx)
	if err != nil {
		return err
	}

	for _, coin := range amt {
		if coin.Denom != settlement && coin.Denom != bond {
			return errorsmod.Wrapf(identityv1.ErrDenomNotAccepted, "the hosting account %s holds only %s and %s, not %s", account, settlement, bond, coin.Denom)
		}
	}

	return nil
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

// Denominations returns the two denominations of the hosting account.
func (d hostingDenominations) Denominations(ctx context.Context) ([]string, error) {
	settlement, err := d.SettlementDenom(ctx)
	if err != nil {
		return nil, err
	}

	bond, err := d.BondDenom(ctx)
	if err != nil {
		return nil, err
	}

	return []string{settlement, bond}, nil
}

func (d hostingDenominations) SettlementDenom(ctx context.Context) (string, error) {
	return d.budget.SettlementDenom(ctx)
}

func (d hostingDenominations) BondDenom(ctx context.Context) (string, error) {
	return d.staking.BondDenom(ctx)
}
