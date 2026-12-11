package app_test

import (
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// TestXs3KeeperIsRegisteredInTheTransferRoles checks that the app registers the xs3 keeper with the
// identity keeper as a holder, a transfer guard, a transfer hook and a funds holder (XS-4, XS-69,
// XS-70): an organization with a bucket cannot be deleted, its IDENTITY takeover is blocked until
// the bucket is deleted, the deposits of its buckets count as funds in the minimum conditions of the
// WHOLE takeover (ID-81), and the module account exists with the deposits.
func TestXs3KeeperIsRegisteredInTheTransferRoles(t *testing.T) {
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

	ik, xk, bank := app.Keepers.Aura.Identity, app.Keepers.Aura.Xs3, app.Keepers.Cosmos.Bank

	params, err := ik.Params(ctx)
	require.NoError(t, err)

	price, deposit, err := params.NamePrice("acme-corp")
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, seller, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, send(&identityv1.MsgCreateIdentity{ControlKey: seller.String(), Name: "acme-corp", ActiveKey: seller.String()}))

	identity, err := ik.IdentityByName(ctx, "acme-corp")
	require.NoError(t, err)

	xs3Params, err := xk.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, xs3v1.DefaultParams(), xs3Params, "the default genesis holds the default params")
	require.True(t, xs3Params.BucketDeposit.IsPositive())

	hosting := ik.HostingAccount(identity.Id)
	require.NoError(t, fund(ctx, app, hosting, sdk.NewCoins(xs3Params.BucketDeposit)))
	require.NoError(t, send(&xs3v1.MsgCreateBucket{
		Signer: hosting.String(), IdentityId: identity.Id, Name: "docs", Custody: identityv1.Custody_CUSTODY_PLATFORM,
		XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: false}, MinCopies: 1,
	}))
	require.Empty(t, bank.GetAllBalances(ctx, hosting), "the deposit left the hosting account, so only the guard can block")
	require.Equal(t, sdk.NewCoins(xs3Params.BucketDeposit), bank.GetAllBalances(ctx, app.Keepers.Cosmos.Acct.GetModuleAddress(xs3v1.ModuleName)))
	require.NoError(t, xk.CheckInvariants(ctx))

	// The holder: the identity with a bucket cannot be deleted, at the identity module's door.
	held, err := xk.Holds(ctx, identity.Id)
	require.NoError(t, err)
	require.True(t, held)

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
	}), identityv1.ErrTransferBlocked, "an active bucket blocks the IDENTITY takeover (XS-70)")

	whole := identityv1.TransferMode_TRANSFER_MODE_WHOLE
	offer(whole, buyer, nil)
	require.ErrorIs(t, send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: "acme-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: whole,
		ExpectedFunds: sdk.NewCoins(xs3Params.BucketDeposit.Add(sdk.NewInt64Coin(xs3Params.BucketDeposit.Denom, 1))),
	}), identityv1.ErrTransferConditions, "the deposits count as funds, but one more is too many")
	require.NoError(t, send(&identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: "acme-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL, TransferMode: whole,
		ExpectedFunds: sdk.NewCoins(xs3Params.BucketDeposit),
	}), "the deposits are reported as funds")

	// The WHOLE takeover leaves the bucket and its deposit with the organization (XS-59, XS-69): the
	// hook did nothing.
	funds, err := xk.OrganizationFunds(ctx, identity.Id)
	require.NoError(t, err)
	require.Equal(t, sdk.NewCoins(xs3Params.BucketDeposit), funds)
	require.NoError(t, xk.CheckInvariants(ctx))
}
