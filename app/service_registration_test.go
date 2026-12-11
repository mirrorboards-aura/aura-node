package app_test

import (
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// TestServiceKeeperIsRegisteredInTheTransferRoles checks that the app registers the service keeper
// with the identity keeper as a transfer guard and as a funds holder, besides the holder of ID-35:
// the IDENTITY takeover of an organization with a service in its namespace is blocked (ID-71,
// SV-50), and the deposits of its services count as its funds in the minimum conditions of the
// WHOLE takeover (ID-81, SV-50).
func TestServiceKeeperIsRegisteredInTheTransferRoles(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	ctx := app.NewContext(false).WithBlockHeader(cmtproto.Header{ChainID: "aura-1", Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()})

	address := func(n byte) sdk.AccAddress {
		return sdk.AccAddress([]byte{n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n, n})
	}
	seller, buyer, refund := address(1), address(2), address(3)

	send := func(msg sdk.Msg) error {
		handler := app.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler, "%T", msg)

		_, err := handler(ctx, msg)

		return err
	}

	ik, sk, bank := app.Keepers.Aura.Identity, app.Keepers.Aura.Service, app.Keepers.Cosmos.Bank

	params, err := ik.Params(ctx)
	require.NoError(t, err)

	price, deposit, err := params.NamePrice("acme-corp")
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, seller, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, send(&identityv1.MsgCreateIdentity{ControlKey: seller.String(), Name: "acme-corp", ActiveKey: seller.String()}))

	identity, err := ik.IdentityByName(ctx, "acme-corp")
	require.NoError(t, err)

	serviceParams, err := sk.Params(ctx)
	require.NoError(t, err)
	require.True(t, serviceParams.ServiceDeposit.IsPositive())
	require.NoError(t, fund(ctx, app, ik.HostingAccount(identity.Id), sdk.NewCoins(serviceParams.ServiceDeposit)))
	require.NoError(t, send(&servicev1.MsgCreateService{Signer: seller.String(), Name: "agent", Sealed: true}))
	require.Empty(t, bank.GetAllBalances(ctx, ik.HostingAccount(identity.Id)), "the deposit left the hosting account, so only the guard can block")

	offer := func(mode identityv1.TransferMode, to, refundTo sdk.AccAddress) {
		msg := &identityv1.MsgOfferKey{Signer: seller.String(), IdentityId: identity.Id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL, Key: to.String(), TransferMode: mode}
		if refundTo != nil {
			msg.RefundAddress = refundTo.String()
		}

		require.NoError(t, send(msg))
	}

	identityMode := identityv1.TransferMode_TRANSFER_MODE_IDENTITY
	offer(identityMode, buyer, refund)
	require.ErrorIs(t, send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: "acme-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: identityMode, RefundAddress: refund.String(),
	}), identityv1.ErrTransferBlocked)

	whole := identityv1.TransferMode_TRANSFER_MODE_WHOLE
	offer(whole, buyer, nil)
	require.ErrorIs(t, send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: "acme-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: whole,
		ExpectedFunds: sdk.NewCoins(serviceParams.ServiceDeposit.Add(sdk.NewInt64Coin(serviceParams.ServiceDeposit.Denom, 1))),
	}), identityv1.ErrTransferConditions, "the deposits count as funds, but one more is too many")
	require.NoError(t, send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: "acme-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: whole,
		ExpectedFunds: sdk.NewCoins(serviceParams.ServiceDeposit),
	}), "the deposits are reported as funds")
}

// fund mints coins to address.
func fund(ctx sdk.Context, app *aura.AuraApp, address sdk.AccAddress, coins sdk.Coins) error {
	bank := app.Keepers.Cosmos.Bank
	if err := bank.MintCoins(ctx, "mint", coins); err != nil {
		return err
	}

	return bank.SendCoinsFromModuleToAccount(ctx, "mint", address, coins)
}
