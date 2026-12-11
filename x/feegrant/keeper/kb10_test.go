package keeper_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/feegrant"
	feegranttestutil "cosmossdk.io/x/feegrant/testutil"

	codecaddress "github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/testutil"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/mirrorboards-aura/aura-node/x/feegrant/keeper"
	"github.com/mirrorboards-aura/aura-node/x/feegrant/module"
)

// KB-10 regression tests: the expiry queue entry of a revoked or exhausted
// grant must be removed under the key of the (granter, grantee) pair, so that
// the old expiry never deletes a newer grant of the same pair.

type kb10Env struct {
	ctx     sdk.Context
	keeper  keeper.Keeper
	store   *storetypes.KVStoreKey
	granter sdk.AccAddress
	grantee sdk.AccAddress
	t0      time.Time
}

func newKB10Env(t *testing.T) kb10Env {
	t.Helper()
	addrs := simtestutil.CreateIncrementalAccounts(2)
	key := storetypes.NewKVStoreKey(feegrant.StoreKey)
	testCtx := testutil.DefaultContextWithDB(t, key, storetypes.NewTransientStoreKey("transient_test"))
	encCfg := moduletestutil.MakeTestEncodingConfig(module.AppModuleBasic{})

	ctrl := gomock.NewController(t)
	accountKeeper := feegranttestutil.NewMockAccountKeeper(ctrl)
	for _, a := range addrs {
		accountKeeper.EXPECT().GetAccount(gomock.Any(), a).Return(authtypes.NewBaseAccountWithAddress(a)).AnyTimes()
	}
	accountKeeper.EXPECT().AddressCodec().Return(codecaddress.NewBech32Codec("cosmos")).AnyTimes()
	bankKeeper := feegranttestutil.NewMockBankKeeper(ctrl)
	bankKeeper.EXPECT().BlockedAddr(gomock.Any()).Return(false).AnyTimes()

	k := keeper.NewKeeper(encCfg.Codec, runtime.NewKVStoreService(key), accountKeeper).SetBankKeeper(bankKeeper)
	ctx := testCtx.Ctx
	return kb10Env{ctx: ctx, keeper: k, store: key, granter: addrs[0], grantee: addrs[1], t0: ctx.BlockTime()}
}

func (e kb10Env) at(d time.Duration) sdk.Context { return e.ctx.WithBlockTime(e.t0.Add(d)) }

func (e kb10Env) queueEntries(t *testing.T) int {
	t.Helper()
	store := e.ctx.KVStore(e.store)
	it := storetypes.KVStorePrefixIterator(store, feegrant.FeeAllowanceQueueKeyPrefix)
	defer it.Close()
	n := 0
	for ; it.Valid(); it.Next() {
		n++
	}
	return n
}

func (e kb10Env) grant(t *testing.T, a *feegrant.BasicAllowance) {
	t.Helper()
	require.NoError(t, e.keeper.GrantAllowance(e.ctx, e.granter, e.grantee, a))
}

func (e kb10Env) has(t *testing.T, ctx sdk.Context) bool {
	t.Helper()
	a, err := e.keeper.GetAllowance(ctx, e.granter, e.grantee)
	if errors.Is(err, sdkerrors.ErrNotFound) {
		return false
	}
	require.NoError(t, err)
	return a != nil
}

func limit(n int64) sdk.Coins { return sdk.NewCoins(sdk.NewCoin("atom", sdkmath.NewInt(n))) }

func TestKB10RevokedGrantDoesNotExpireRenewedGrant(t *testing.T) {
	for name, renewed := range map[string]func(e kb10Env) *feegrant.BasicAllowance{
		"renewed without expiry": func(kb10Env) *feegrant.BasicAllowance { return &feegrant.BasicAllowance{SpendLimit: limit(10)} },
		"renewed with later expiry": func(e kb10Env) *feegrant.BasicAllowance {
			exp := e.t0.Add(48 * time.Hour)
			return &feegrant.BasicAllowance{SpendLimit: limit(10), Expiration: &exp}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newKB10Env(t)
			t1 := e.t0.Add(time.Hour)
			e.grant(t, &feegrant.BasicAllowance{SpendLimit: limit(10), Expiration: &t1})
			_, err := keeper.NewMsgServerImpl(e.keeper).RevokeAllowance(e.ctx, &feegrant.MsgRevokeAllowance{
				Granter: e.granter.String(), Grantee: e.grantee.String(),
			})
			require.NoError(t, err)
			require.Zero(t, e.queueEntries(t), "revoke leaves an expiry queue entry")

			e.grant(t, renewed(e))
			after := e.at(2 * time.Hour)
			require.NoError(t, e.keeper.RemoveExpiredAllowances(after, 200))
			require.True(t, e.has(t, after), "renewed grant was deleted by the old expiry")
		})
	}
}

func TestKB10ExhaustedGrantDoesNotExpireRenewedGrant(t *testing.T) {
	e := newKB10Env(t)
	t1 := e.t0.Add(time.Hour)
	e.grant(t, &feegrant.BasicAllowance{SpendLimit: limit(5), Expiration: &t1})
	require.NoError(t, e.keeper.UseGrantedFees(e.ctx, e.granter, e.grantee, limit(5), nil))
	require.False(t, e.has(t, e.ctx), "exhausted grant is still present")
	require.Zero(t, e.queueEntries(t), "exhaustion leaves an expiry queue entry")

	e.grant(t, &feegrant.BasicAllowance{SpendLimit: limit(10)})
	after := e.at(2 * time.Hour)
	require.NoError(t, e.keeper.RemoveExpiredAllowances(after, 200))
	require.True(t, e.has(t, after), "renewed grant was deleted by the old expiry")
}

func TestKB10OrdinaryExpiryRemovesGrantAndQueueEntry(t *testing.T) {
	e := newKB10Env(t)
	t1 := e.t0.Add(time.Hour)
	e.grant(t, &feegrant.BasicAllowance{SpendLimit: limit(10), Expiration: &t1})
	require.Equal(t, 1, e.queueEntries(t))

	before := e.at(30 * time.Minute)
	require.NoError(t, e.keeper.RemoveExpiredAllowances(before, 200))
	require.True(t, e.has(t, before), "grant removed before its expiry")

	after := e.at(2 * time.Hour)
	require.NoError(t, e.keeper.RemoveExpiredAllowances(after, 200))
	require.False(t, e.has(t, after), "grant survived its expiry")
	require.Zero(t, e.queueEntries(t))
}
