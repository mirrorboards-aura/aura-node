package app_test

import (
	"bytes"
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	secretv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/secret/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
	apptypes "github.com/mirrorboards-aura/aura-node/app/types"
)

// TestSecretKeeperIsRegisteredAsAHolderOfServices checks that the app registers the secret keeper with
// the service keeper as a holder of services (SE-7, SV-52): a service with a secret cannot be deleted
// (ErrServiceHeld) until its secrets are deleted, the secret messages are routed, and the default
// genesis holds the default params.
func TestSecretKeeperIsRegisteredAsAHolderOfServices(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	ctx := app.NewContext(false).WithBlockHeader(cmtproto.Header{ChainID: "aura-1", Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()})

	owner := sdk.AccAddress(bytes.Repeat([]byte{1}, 20))

	send := func(msg sdk.Msg) error {
		handler := app.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler, "%T", msg)

		_, err := handler(ctx, msg)

		return err
	}

	ik, sk, secrets := app.Keepers.Aura.Identity, app.Keepers.Aura.Service, app.Keepers.Aura.Secret

	params, err := secrets.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, secretv1.DefaultParams(), params, "the default genesis holds the default params")

	idParams, err := ik.Params(ctx)
	require.NoError(t, err)

	price, deposit, err := idParams.NamePrice("acme-corp")
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, owner, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, send(&identityv1.MsgCreateIdentity{ControlKey: owner.String(), Name: "acme-corp", ActiveKey: owner.String()}))

	identity, err := ik.IdentityByName(ctx, "acme-corp")
	require.NoError(t, err)

	serviceParams, err := sk.Params(ctx)
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, ik.HostingAccount(identity.Id), sdk.NewCoins(serviceParams.ServiceDeposit)))
	require.NoError(t, send(&servicev1.MsgCreateService{Signer: owner.String(), Name: "api", Kind: servicev1.KindXmcp, CapabilitiesHash: bytes.Repeat([]byte{7}, 32)}))

	service, err := sk.Service(ctx, 1)
	require.NoError(t, err)

	require.NoError(t, send(&secretv1.MsgSetSecret{
		Signer: owner.String(), ServiceId: service.Id, Name: "token", Incarnation: bytes.Repeat([]byte{1}, 16),
		Custody: identityv1.Custody_CUSTODY_PLATFORM, XRequireTee: &secretv1.MsgSetSecret_RequireTee{RequireTee: false},
		ContentHash: bytes.Repeat([]byte{2}, 32),
	}))
	require.NoError(t, secrets.CheckInvariants(ctx))

	require.ErrorIs(t, send(&servicev1.MsgDeleteService{Signer: owner.String(), ServiceId: service.Id}), servicev1.ErrServiceHeld)

	require.NoError(t, send(&secretv1.MsgDeleteSecret{Signer: owner.String(), ServiceId: service.Id, Name: "token", ExpectedVersion: 1}))
	require.NoError(t, send(&servicev1.MsgDeleteService{Signer: owner.String(), ServiceId: service.Id}))
	require.NoError(t, secrets.CheckInvariants(ctx))
}

// TestSecretModuleIsInTheGenesisAfterService checks that the secret genesis is imported after the
// identity and service genesis, since every secret names a service (SE-11).
func TestSecretModuleIsInTheGenesisAfterService(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	order := app.MM.OrderInitGenesis

	index := func(name string) int {
		for i, n := range order {
			if n == name {
				return i
			}
		}

		return -1
	}

	require.GreaterOrEqual(t, index(secretv1.ModuleName), 0)
	require.Greater(t, index(secretv1.ModuleName), index(identityv1.ModuleName))
	require.Greater(t, index(secretv1.ModuleName), index(servicev1.ModuleName))
}

// TestSecretMessagesAreNotOnTheListsOfIdentity checks that the secret messages are on neither list
// that the spec fixes: they go through authz, a proposal and a hosting wrapper like the management of
// a service (SE-9), and the hosting account does not send them (ID-74).
func TestSecretMessagesAreNotOnTheListsOfIdentity(t *testing.T) {
	list := apptypes.HostingMsgTypeURLs()

	for _, msg := range []sdk.Msg{&secretv1.MsgSetSecret{}, &secretv1.MsgDeleteSecret{}, &secretv1.MsgUpdateParams{}} {
		require.NotContains(t, list, sdk.MsgTypeURL(msg))
	}

	for name, msg := range secretViaAuthz() {
		for _, tx := range []sdk.Msg{msg, execOf(msg), execOf(execOf(msg)), proposalOf(t, execOf(msg)), hostingOf(t, msg)} {
			called, err := runDirect(t, tx)
			require.NoError(t, err, name)
			require.True(t, called, name)
		}
	}
}

// secretViaAuthz are the messages of the secret module, which the grantee of the active key may send
// (SE-9).
func secretViaAuthz() map[string]sdk.Msg {
	signer := directAddr(1).String()

	return map[string]sdk.Msg{
		"MsgSetSecret":    &secretv1.MsgSetSecret{Signer: signer, ServiceId: 1, Name: "token"},
		"MsgDeleteSecret": &secretv1.MsgDeleteSecret{Signer: signer, ServiceId: 1, Name: "token"},
	}
}
