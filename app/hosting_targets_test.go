package app_test

import (
	"fmt"
	"testing"

	sdkmath "cosmossdk.io/math"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	oraclev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// hostingExec packs msgs into a MsgHostingExec of the identity of the setup, signed by its owner.
func (s *hostingSetup) hostingExec(msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	s.t.Helper()

	anys := make([]*codectypes.Any, len(msgs))
	for i, m := range msgs {
		packed, err := codectypes.NewAnyWithValue(m)
		require.NoError(s.t, err)

		anys[i] = packed
	}

	return &identityv1.MsgHostingExec{Signer: s.owner.String(), IdentityId: s.id, Msgs: anys}
}

// escrowOf creates the escrow account of the deployment dseq of owner with a deposit of owner.
func (s *hostingSetup) escrowOf(owner sdk.AccAddress, dseq uint64) escrowid.Account {
	s.t.Helper()

	id := escrowid.Account{Scope: escrowid.ScopeDeployment, XID: fmt.Sprintf("%s/%d", owner, dseq)}
	coin := sdk.NewCoin(sdkutil.DenomUact, sdkmath.NewInt(1000))

	require.NoError(s.t, fund(s.ctx, s.app, owner, sdk.NewCoins(coin)))
	require.NoError(s.t, s.app.Keepers.Aura.Escrow.AccountCreate(s.ctx, id, owner, []etypes.Depositor{{
		Owner: owner.String(), Height: s.ctx.BlockHeight(), Source: deposit.SourceBalance, Balance: sdk.NewDecCoinFromCoin(coin),
	}}))

	return id
}

func (s *hostingSetup) escrowFunds(id escrowid.Account) sdkmath.LegacyDec {
	s.t.Helper()

	accounts, err := s.app.Keepers.Aura.Escrow.GetAccount(s.ctx, id)
	require.NoError(s.t, err)

	return accounts.State.Funds[0].Amount
}

// priceOfAKT gives the oracle a healthy price of AKT, which a swap of bme needs to be requested.
func (s *hostingSetup) priceOfAKT() {
	s.t.Helper()

	id := oraclev1.DataID{Denom: sdkutil.DenomAkt, BaseDenom: sdkutil.DenomUSD}
	price := sdkmath.LegacyMustNewDecFromStr("1.5")
	oracle := s.app.Keepers.Aura.Oracle

	require.NoError(s.t, oracle.SetAggregatedPrice(s.ctx, id, oraclev1.AggregatedPrice{
		Denom: sdkutil.DenomAkt, TWAP: price, MedianPrice: price, MinPrice: price, MaxPrice: price, Timestamp: s.ctx.BlockTime(),
	}))
	require.NoError(s.t, oracle.SetPriceHealth(s.ctx, id, oraclev1.PriceHealth{Denom: sdkutil.DenomAkt, IsHealthy: true, HasMinSources: true, DeviationOk: true}))
}

func (s *hostingSetup) depositTo(id escrowid.Account, amount int64) *escrowv1.MsgAccountDeposit { //nolint:unparam // every test deposits 10, the parameter documents the amount
	return &escrowv1.MsgAccountDeposit{
		Signer: s.hosted.String(), ID: id,
		Deposit: deposit.Deposit{Amount: sdk.NewInt64Coin(sdkutil.DenomUact, amount), Sources: deposit.Sources{deposit.SourceBalance}},
	}
}

// ID-74: a bme message of the list in MsgHostingExec has the hosting account as its destination.
// MsgBurnMint, MsgMintACT and MsgBurnACT take any To, so the message moves the minted coins to a
// stranger otherwise.
func TestHostingAccount_BmeDestinationIsTheHostingAccount(t *testing.T) {
	stranger := sdk.AccAddress([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7})

	messages := func(s *hostingSetup, to sdk.AccAddress) map[string]sdk.Msg {
		return map[string]sdk.Msg{
			"MsgMintACT": &bmetypes.MsgMintACT{Owner: s.hosted.String(), To: to.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUakt, 10)},
			"MsgBurnACT": &bmetypes.MsgBurnACT{Owner: s.hosted.String(), To: to.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUact, 10)},
			"MsgBurnMint": &bmetypes.MsgBurnMint{
				Owner: s.hosted.String(), To: to.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUact, 10), DenomToMint: sdkutil.DenomUakt,
			},
		}
	}

	for name := range messages(newHostingSetup(t), stranger) {
		t.Run(name, func(t *testing.T) {
			s := newHostingSetup(t)
			s.priceOfAKT()
			require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100), sdk.NewInt64Coin(sdkutil.DenomUact, 100))))

			require.ErrorIs(t, s.send(s.hostingExec(messages(s, stranger)[name])), identityv1.ErrInvalidHostingMsg, "a stranger as the destination")

			pending, err := s.app.Keepers.Aura.Bme.HasPendingFrom(s.ctx, s.hosted.String())
			require.NoError(t, err)
			require.False(t, pending, "nothing was requested")

			// The vault of the genesis of the app halts the creation of ACT (the collateral ratio is
			// zero), so MsgMintACT passes the shape check and stops at the circuit breaker of bme.
			err = s.send(s.hostingExec(messages(s, s.hosted)[name]))
			require.NotErrorIs(t, err, identityv1.ErrInvalidHostingMsg, "the hosting account as the destination")

			if name == "MsgMintACT" {
				require.ErrorIs(t, err, bmetypes.ErrCircuitBreakerActive)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

// ID-80, ID-74: a grant of HostingExecAuthorization that lists only a bme type, without MsgSend,
// does not let the grantee move the minted coins to a stranger.
func TestHostingAccount_BmeGrantCannotSendToAStranger(t *testing.T) {
	s := newHostingSetup(t)
	s.priceOfAKT()
	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUact, 100))))

	grantee := sdk.AccAddress([]byte{5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5})
	stranger := sdk.AccAddress([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7})

	ak := s.app.Keepers.Cosmos.Authz
	require.NoError(t, ak.SaveGrant(s.ctx, grantee, s.owner, &identityv1.HostingExecAuthorization{
		MsgTypeUrls: []string{sdk.MsgTypeURL(&bmetypes.MsgBurnACT{})},
	}, nil))

	dispatch := func(to sdk.AccAddress) error {
		_, err := ak.DispatchActions(s.ctx, grantee, []sdk.Msg{s.hostingExec(&bmetypes.MsgBurnACT{
			Owner: s.hosted.String(), To: to.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUact, 10),
		})})

		return err
	}

	require.ErrorIs(t, dispatch(stranger), identityv1.ErrInvalidHostingMsg)
	require.NoError(t, dispatch(s.hosted))
}

// ID-74: MsgAccountDeposit in MsgHostingExec names the escrow of a deployment of the hosting
// account. A deposit into the escrow of another owner would pass the money to the provider of that
// deployment; an escrow of a bid is not a deployment of the tenant either.
func TestHostingAccount_DepositGoesToTheOwnDeployment(t *testing.T) {
	s := newHostingSetup(t)
	stranger := sdk.AccAddress([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7})

	own := s.escrowOf(s.hosted, 1)
	foreign := s.escrowOf(stranger, 2)

	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUact, 100))))

	before := s.escrowFunds(foreign)
	require.ErrorIs(t, s.send(s.hostingExec(s.depositTo(foreign, 10))), identityv1.ErrInvalidHostingMsg)
	require.True(t, before.Equal(s.escrowFunds(foreign)), "the escrow of the stranger got nothing")

	bid := escrowid.Account{Scope: escrowid.ScopeBid, XID: fmt.Sprintf("%s/1/1/1/%s", s.hosted, stranger)}
	require.ErrorIs(t, s.send(s.hostingExec(s.depositTo(bid, 10))), identityv1.ErrInvalidHostingMsg)

	ownBefore := s.escrowFunds(own)
	require.NoError(t, s.send(s.hostingExec(s.depositTo(own, 10))))
	require.True(t, ownBefore.Add(sdkmath.LegacyNewDec(10)).Equal(s.escrowFunds(own)))
}

// ID-80, ID-74: a grant of HostingExecAuthorization that lists only MsgAccountDeposit does not let
// the grantee deposit the money of the hosting account into the escrow of a stranger.
func TestHostingAccount_DepositGrantCannotPayAStrangersEscrow(t *testing.T) {
	s := newHostingSetup(t)
	stranger := sdk.AccAddress([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7})
	grantee := sdk.AccAddress([]byte{5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5})

	own := s.escrowOf(s.hosted, 1)
	foreign := s.escrowOf(stranger, 2)

	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUact, 100))))

	ak := s.app.Keepers.Cosmos.Authz
	require.NoError(t, ak.SaveGrant(s.ctx, grantee, s.owner, &identityv1.HostingExecAuthorization{
		MsgTypeUrls: []string{sdk.MsgTypeURL(&escrowv1.MsgAccountDeposit{})},
	}, nil))

	dispatch := func(to escrowid.Account) error {
		_, err := ak.DispatchActions(s.ctx, grantee, []sdk.Msg{s.hostingExec(s.depositTo(to, 10))})

		return err
	}

	before := s.escrowFunds(foreign)
	require.ErrorIs(t, dispatch(foreign), identityv1.ErrInvalidHostingMsg)
	require.True(t, before.Equal(s.escrowFunds(foreign)), "the escrow of the stranger got nothing")

	ownBefore := s.escrowFunds(own)
	require.NoError(t, dispatch(own))
	require.True(t, ownBefore.Add(sdkmath.LegacyNewDec(10)).Equal(s.escrowFunds(own)))
}
