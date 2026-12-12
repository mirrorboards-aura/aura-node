package handler_test

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	attr "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/attributes/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/testutil"

	"github.com/mirrorboards-aura/aura-node/testutil/state"
	bmemodule "github.com/mirrorboards-aura/aura-node/x/bme"
)

// mockBank lets every transfer of the deposits of bids through.
func mockBank(suite *testSuite) {
	suite.PrepareMocks(func(ts *state.TestSuite) {
		bkeeper := ts.BankKeeper()

		bkeeper.On("SendCoinsFromAccountToModule", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
		bkeeper.On("MintCoins", mock.Anything, bmemodule.ModuleName, mock.Anything).Return(nil)
		bkeeper.On("BurnCoins", mock.Anything, bmemodule.ModuleName, mock.Anything).Return(nil)
		bkeeper.On("SendCoinsFromModuleToAccount", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
		bkeeper.On("SendCoinsFromModuleToModule", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
	})
}

// bidWithEscrow makes a bid of a new provider through MsgCreateBid, which opens its escrow account.
func (st *testSuite) bidWithEscrow(order mvbeta.Order, attrs attr.Attributes) mv1.BidID {
	st.t.Helper()

	provider := st.createProvider(attrs).Owner
	providerAddr, err := sdk.AccAddressFromBech32(provider)
	require.NoError(st.t, err)

	msg := &mvbeta.MsgCreateBid{
		ID:    mv1.MakeBidID(order.ID, providerAddr),
		Price: sdk.NewDecCoin(sdkutil.DenomUact, sdkmath.NewInt(1)),
		Deposit: deposit.Deposit{
			Amount:  mvbeta.DefaultBidMinDepositACT,
			Sources: deposit.Sources{deposit.SourceBalance},
		},
	}

	_, err = st.handler(st.Context(), msg)
	require.NoError(st.t, err)

	return msg.ID
}

// The escrow keeper reports every closed account to the hooks. The account of a bid has no
// deployment, and closing it must not fail.
func TestCloseEscrowOfBidFiresNoHookError(t *testing.T) {
	suite := setupTestSuite(t)
	mockBank(suite)

	order, gspec := suite.createOrder(testutil.Resources(t, testutil.WithDenom("uact")))
	bid := suite.bidWithEscrow(order, gspec.Requirements.Attributes)

	require.NoError(t, suite.EscrowKeeper().AccountClose(suite.Context(), bid.ToEscrowAccountID()))

	account, err := suite.EscrowKeeper().GetAccount(suite.Context(), bid.ToEscrowAccountID())
	require.NoError(t, err)
	require.Equal(t, etypes.StateClosed, account.State.State)
}

// MsgCreateLease closes the escrow accounts of the bids that lost, and stops at the first account
// that fails to close, without an error of the message. Every losing bid must be lost and closed.
func TestCreateLeaseClosesEveryLosingBid(t *testing.T) {
	suite := setupTestSuite(t)
	mockBank(suite)

	order, gspec := suite.createOrder(testutil.Resources(t, testutil.WithDenom("uact")))

	winner := suite.bidWithEscrow(order, gspec.Requirements.Attributes)
	losers := []mv1.BidID{suite.bidWithEscrow(order, gspec.Requirements.Attributes), suite.bidWithEscrow(order, gspec.Requirements.Attributes), suite.bidWithEscrow(order, gspec.Requirements.Attributes)}

	// the payment of the lease is made from the escrow account of the deployment
	owner := sdk.MustAccAddressFromBech32(order.ID.Owner)
	coin := sdk.NewCoin(sdkutil.DenomUact, sdkmath.NewInt(1_000_000))
	require.NoError(t, suite.EscrowKeeper().AccountCreate(suite.Context(), order.ID.GroupID().DeploymentID().ToEscrowAccountID(), owner, []etypes.Depositor{{
		Owner: owner.String(), Height: suite.Context().BlockHeight(), Source: deposit.SourceBalance, Balance: sdk.NewDecCoinFromCoin(coin),
	}}))

	_, err := suite.handler(suite.Context(), &mvbeta.MsgCreateLease{BidID: winner})
	require.NoError(t, err)

	for _, id := range losers {
		bid, found := suite.MarketKeeper().GetBid(suite.Context(), id)
		require.True(t, found)
		require.Equal(t, mvbeta.BidLost, bid.State, "bid of %s", id.Provider)

		account, err := suite.EscrowKeeper().GetAccount(suite.Context(), id.ToEscrowAccountID())
		require.NoError(t, err)
		require.Equal(t, etypes.StateClosed, account.State.State, "escrow of %s", id.Provider)
	}
}
