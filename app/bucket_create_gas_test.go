package app_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/feegrant"
	abci "github.com/cometbft/cometbft/abci/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/aura/names"
	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	apptypes "github.com/mirrorboards-aura/aura-node/app/types"
)

// The gas of MsgHostingExec{MsgCreateBucket} (ID-74, XS-59), the transaction of `x s3 mb` that follows the swap
// of AKT to ACT in bme. x cannot simulate it before the block of the swap, so its plan assumes the gas; the test
// gives that assumption its measurement. Each row runs twice on one fresh app: simulated as x simulates (an
// empty signature and a fee of one unit, BaseApp.Simulate on the committed state, the path of the Simulate
// query) and delivered signed in the block after an empty one (BaseApp.SimDeliver). The state is what the swap left: the
// hosting account holds AKT for the deposits of the default params and the minted ACT, and the signer, which
// signed the swap, has its public key on its account and the sequence 1. The test prints the table and fails
// when a row reaches its limit, the heaviest measured gas times 1.5 rounded up to full 10 000 (gasLimitOf).

// bucketGasCase is one row of the table.
type bucketGasCase struct {
	row string
	// heavy is the heaviest bucket that `x s3 mb` can ask for: of an identity in the space of the organization
	// with a label of the longest length, with a name of the longest length (ID-25; the address of XS-5 still
	// fits), custody platform, which stores the epoch, and min_copies 2, as the second bucket of that identity.
	heavy bool
	// delegated sends MsgHostingExec inside MsgExec of a delegated key whose HostingExecAuthorization lists every
	// type of ID-74 and names a budget subject, with the fee from a feegrant with a spend limit, as x grants
	// them (X-29, X-30). The hook of BU-30 measures the money of the organization around the message; the
	// deposit stays in the funds of the organization (ID-81), so nothing is charged. Otherwise the active key
	// signs and pays.
	delegated bool
}

var bucketGasCases = []bucketGasCase{
	{row: "T  typical: bucket of the organization, active key signs and pays"},
	{row: "H  heaviest of x s3 mb: identity in the space, 32-char label and name, 2 copies, its second bucket", heavy: true},
	{row: "G  H inside MsgExec of a delegated key, grant of ID-74 with a subject, feegrant", heavy: true, delegated: true},
}

// bucketGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without
// a limit fails the test, so a new row needs its limit.
var bucketGasLimits = map[string]uint64{
	"T  typical: bucket of the organization, active key signs and pays":                                  160_000,
	"H  heaviest of x s3 mb: identity in the space, 32-char label and name, 2 copies, its second bucket": 170_000,
	"G  H inside MsgExec of a delegated key, grant of ID-74 with a subject, feegrant":                    230_000,
}

// bucketGasName is a typical name of a bucket of `x s3 mb`.
const bucketGasName = "docs"

// bucketRig is an app with acme-corp in the state that the swap left, and the transaction of the row.
type bucketRig struct {
	c       *spendChain
	key     cryptotypes.PrivKey // the signer of the transaction
	granter sdk.AccAddress      // the fee granter, nil when the signer pays
	msg     sdk.Msg             // the one message of the transaction
}

func newBucketRig(t *testing.T, tc bucketGasCase) *bucketRig {
	t.Helper()

	c := newSpendChain(t)
	ctx := c.ctx()
	acme := c.acme

	params, err := c.app.Keepers.Aura.Xs3.Params(ctx)
	require.NoError(t, err)
	require.Equal(t, sdkutil.DenomUakt, params.BucketDeposit.Denom, "the default params take the deposit in AKT")

	// What the swap left: AKT for two deposits and change, and the minted ACT.
	deposits := params.BucketDeposit.Amount.MulRaw(2).AddRaw(4_000_000)
	require.NoError(t, fund(ctx, c.app, acme.hosted, sdk.NewCoins(sdk.NewCoin(sdkutil.DenomUakt, deposits), sdk.NewInt64Coin(sdkutil.DenomUact, 25_000_000))))
	require.NoError(t, fund(ctx, c.app, acme.addr, uact(1_000)))

	bucket := func(identity uint64, name string, copies uint32) *xs3v1.MsgCreateBucket {
		return &xs3v1.MsgCreateBucket{
			Signer: acme.hosted.String(), IdentityId: identity, Name: name, Custody: identityv1.Custody_CUSTODY_PLATFORM,
			XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: true}, MinCopies: copies,
		}
	}

	measured := bucket(acme.id, bucketGasName, 1)
	identity := acme.id

	if tc.heavy {
		create := &identityv1.MsgCreateOwnedIdentity{Signer: acme.addr.String(), Label: strings.Repeat("s", names.MaxLabelLength)}
		created, err := c.app.MsgServiceRouter().Handler(create)(ctx, create)
		require.NoError(t, err)

		var owned identityv1.MsgCreateOwnedIdentityResponse
		require.NoError(t, c.app.AppCodec().Unmarshal(created.MsgResponses[0].Value, &owned))

		identity = owned.IdentityId
		c.mustHandle(hostingExec(t, acme, bucket(identity, bucketGasName, 1)))
		measured = bucket(identity, strings.Repeat("a", names.MaxLabelLength), 2)
	}

	r := &bucketRig{c: c, key: acme.key, msg: hostingExec(t, acme, measured)}

	if tc.delegated {
		delegated := newKey("delegated")
		grantee := sdk.AccAddress(delegated.PubKey().Address())
		require.NoError(t, fund(ctx, c.app, grantee, uact(1)))

		types := slices.Sorted(slices.Values(apptypes.HostingMsgTypeURLs()))
		subject := &budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_IDENTITY, Id: identity}
		require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(ctx, grantee, acme.addr, &identityv1.HostingExecAuthorization{MsgTypeUrls: types, BudgetSubject: subject}, nil))

		allowance, err := feegrant.NewAllowedMsgAllowance(&feegrant.BasicAllowance{SpendLimit: uact(1_000)}, []string{sdk.MsgTypeURL(&authz.MsgExec{})})
		require.NoError(t, err)
		require.NoError(t, c.app.Keepers.Cosmos.FeeGrant.GrantAllowance(ctx, acme.addr, grantee, allowance))

		exec := authz.NewMsgExec(grantee, []sdk.Msg{r.msg})
		r.key, r.granter, r.msg = delegated, acme.addr, &exec
	}

	// The signer signed the swap: its public key is on its account, and its sequence is 1.
	accounts := c.app.Keepers.Cosmos.Acct
	account := accounts.GetAccount(ctx, sdk.AccAddress(r.key.PubKey().Address()))
	require.NotNil(t, account)
	require.NoError(t, account.SetPubKey(r.key.PubKey()))
	require.NoError(t, account.SetSequence(1))
	accounts.SetAccount(ctx, account)

	return r
}

// messageGas is the gas of the handler of the message alone, on a copy of the state that is thrown away.
func (r *bucketRig) messageGas(t *testing.T) uint64 {
	t.Helper()

	ctx, _ := r.c.ctx().CacheContext()
	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())

	_, err := r.c.app.MsgServiceRouter().Handler(r.msg)(ctx, r.msg)
	require.NoError(t, err)

	return ctx.GasMeter().GasConsumed()
}

// simulatedAndDelivered simulates the transaction as x does on the committed state, then delivers it signed
// in the block after the next one, and returns both gas values.
func (r *bucketRig) simulatedAndDelivered(t *testing.T) (simulated, delivered uint64) {
	t.Helper()

	app, cfg := r.c.app, r.c.app.TxConfig()
	next := r.c.ctx().BlockTime().Add(6 * time.Second)

	bytes, err := cfg.TxEncoder()(r.c.buildTx(t, r.key, r.granter, uact(1), false, r.msg))
	require.NoError(t, err)

	// The setup ran on the state of the block after FinalizeBlock wrote it, so it is written here, and the
	// commit gives it to the state that a simulation reads.
	store, ok := r.c.ctx().MultiStore().(storetypes.CacheMultiStore)
	require.True(t, ok)
	store.Write()

	_, err = app.Commit()
	require.NoError(t, err)

	// One empty block runs the end blockers on the state of the setup, as they have run in reality before x
	// simulates the transaction at its execution (the leader queue of xs3 is empty then), and its commit is what
	// the simulation reads.
	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 2, Time: next})
	require.NoError(t, err)

	_, err = app.Commit()
	require.NoError(t, err)

	info, _, err := app.Simulate(bytes)
	require.NoError(t, err)

	simulated = info.GasUsed

	_, err = app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 3, Time: next.Add(6 * time.Second)})
	require.NoError(t, err)

	info, _, err = app.SimDeliver(cfg.TxEncoder(), r.c.buildTx(t, r.key, r.granter, uact(gasFee), true, r.msg))
	require.NoError(t, err)

	return simulated, info.GasUsed
}

func TestBucketCreateGas_Table(t *testing.T) {
	var table strings.Builder

	fmt.Fprintf(&table, "\n%-100s %9s %9s %9s %9s\n", "case", "simulated", "delivered", "message", "limit")

	type result struct{ simulated, delivered uint64 }

	results := map[string]result{}

	for _, tc := range bucketGasCases {
		r := newBucketRig(t, tc)
		msg := r.messageGas(t)
		simulated, delivered := r.simulatedAndDelivered(t)

		results[tc.row] = result{simulated, delivered}
		fmt.Fprintf(&table, "%-100s %9d %9d %9d %9d\n", tc.row, simulated, delivered, msg, gasLimitOf(max(simulated, delivered)))
	}

	t.Log(table.String())

	for _, tc := range bucketGasCases {
		m := results[tc.row]
		limit, ok := bucketGasLimits[tc.row]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", tc.row, gasLimitOf(max(m.simulated, m.delivered)))
		require.Less(t, max(m.simulated, m.delivered), limit, "row %q: the gas reached its limit", tc.row)
	}
}
