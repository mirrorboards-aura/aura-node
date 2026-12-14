package app_test

import (
	"fmt"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	oraclev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// The gas of the prepay of the escrows of the replicas of a bucket (`x s3 mb --prepay`, `x s3 bucket fund`, the
// owner's E1) and of the swap of AKT to ACT that both send before (XS3 1a step 14b). The rows are measured as the
// other steps of x (xs3_bucket_teardown_gas_test.go): every row on a fresh app, the state made with the handlers of
// the messages, the transaction simulated as x simulates and delivered signed in the block after an empty one.
//
//  1. One MsgHostingExec carries MsgAccountDeposit into the open escrows of n deployments of the hosting account,
//     each with the lease of a replica's group at the maximum price of x, prepaid at its creation for 30 days at that
//     price. An escrow holds that one deposit, or the deposits of 31 other depositors beside it as well. Anyone may
//     deposit into any escrow. Every deposit is an entry of the escrow until a settlement draws it empty, oldest
//     first, or the closing pays it back, and every deposit, settlement and closing reads and writes all of them.
//     The gas grows by the same amount for each entry, so the rows with others give that slope. They are no bound,
//     since the entries have none: the others here deposit from their balance in ACT; an entry from a grant costs
//     more at the closing, and one in another denomination at every deposit and at the closing. The direct path
//     reads no state of xs3 (the handler of x/escrow, and the shape check of MsgHostingExec, which reads only the
//     id of the escrow). The delegated path reads the funds
//     of the organization in xs3 around every message (the budget measure, moneyOf), whose entry is the longest
//     once a replica holds a reserve, so the first lease carries a declared replica. A deposit into an overdrawn
//     escrow is not measured: it settles the escrow and closes it, and x deposits only into open ones. n = 16 is
//     as many as one MsgHostingExec carries (MaxHostingMsgs): the escrows of 8 active replicas and 8 RETAINED ones.
//  2. One MsgHostingExec carries MsgMintACT of the hosting account, the request of the swap. The mint itself runs in
//     the end blocker of x/bme at the next mint epoch, outside the transaction. The swap is requested while the
//     circuit breaker lets ACT be minted and the oracle has a healthy price of AKT, and while the request of another
//     account is pending, so the pending balance of AKT exists and is read and written.
//  3. A probe of the entries for `x s3 rb`: one MsgHostingExec carries MsgCloseDeployment of one such deployment,
//     without a declared replica, whose escrow holds its own deposit alone or the 31 others beside it, which the
//     closing pays back one by one.
//
// The active key of the organization signs MsgHostingExec directly. The deposit is also measured inside MsgExec
// of a delegated key that signs for the first time, with the HostingExecAuthorization of delegateHosting on the
// heaviest budget path, which charges the deposits, and the fee from a feegrant. The swap is measured directly only,
// as x sends it (BU-30). A row fails when its gas reaches its limit (gasLimitOf).

// fundStep is the message of a row.
type fundStep int

const (
	fundDeposit fundStep = iota + 1
	fundSwap
	fundClose
)

// fundGasCase is one row of the table.
type fundGasCase struct {
	step      fundStep
	n         int  // the escrows deposited into or the deployments closed
	others    bool // each escrow holds the deposits of fundOthers other depositors beside its own
	delegated bool // the transaction goes inside MsgExec of a delegated key with a feegrant
}

// fundOthers is how many other depositors have deposited into each escrow in the rows with others.
const fundOthers = 31

// fundPrepay is the deposit of the deployment of a replica at its creation, in uact: the maximum price of x for
// the 432 000 blocks of 30 days (grace_reserve_blocks of the default params), as mb prepays it.
const fundPrepay = 432_000 * replicaMaxPrice

// fundTopUp is one deposit into an escrow, in uact: the price of teardownEscrowBlocks blocks at the maximum price.
// A delegated row charges n of them to the budget path, whose limits are 1e12 (budgetPath).
const fundTopUp = teardownEscrowBlocks * replicaMaxPrice

// fundSwapAmount is the AKT that the measured swap burns, in uakt.
const fundSwapAmount = 10_000_000_000_000

func (tc fundGasCase) row() string {
	if tc.step == fundSwap {
		return "MsgMintACT, while the request of another account is pending"
	}

	title := "MsgAccountDeposit per escrow"
	if tc.step == fundClose {
		title = "MsgCloseDeployment per deployment, probe"
	}

	row := fmt.Sprintf("%s, n=%d, escrow with its own deposit", title, tc.n)
	if tc.others {
		row += fmt.Sprintf(" and %d of others", fundOthers)
	}

	if tc.step == fundDeposit {
		row += ", a declared replica"
	}

	if tc.delegated {
		row += ", MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant"
	}

	return row
}

func fundGasCases() []fundGasCase {
	cases := make([]fundGasCase, 0, 19)

	for _, delegated := range []bool{false, true} {
		for _, others := range []bool{false, true} {
			for _, n := range []int{1, 2, xs3v1.MaxActiveReplicas, identityv1.MaxHostingMsgs} {
				cases = append(cases, fundGasCase{step: fundDeposit, n: n, others: others, delegated: delegated})
			}
		}
	}

	cases = append(cases, fundGasCase{step: fundSwap})

	for _, others := range []bool{false, true} {
		cases = append(cases, fundGasCase{step: fundClose, n: 1, others: others})
	}

	return cases
}

// fundGasLimits are the limits of the rows, from the heaviest measured gas of each (gasLimitOf). A row without a
// limit fails the test, so a new row needs its limit.
var fundGasLimits = map[string]uint64{
	"MsgAccountDeposit per escrow, n=1, escrow with its own deposit, a declared replica":                                                                                                                       140_000,
	"MsgAccountDeposit per escrow, n=2, escrow with its own deposit, a declared replica":                                                                                                                       210_000,
	"MsgAccountDeposit per escrow, n=8, escrow with its own deposit, a declared replica":                                                                                                                       580_000,
	"MsgAccountDeposit per escrow, n=16, escrow with its own deposit, a declared replica":                                                                                                                      1_080_000,
	"MsgAccountDeposit per escrow, n=1, escrow with its own deposit and 31 of others, a declared replica":                                                                                                      280_000,
	"MsgAccountDeposit per escrow, n=2, escrow with its own deposit and 31 of others, a declared replica":                                                                                                      480_000,
	"MsgAccountDeposit per escrow, n=8, escrow with its own deposit and 31 of others, a declared replica":                                                                                                      1_680_000,
	"MsgAccountDeposit per escrow, n=16, escrow with its own deposit and 31 of others, a declared replica":                                                                                                     3_290_000,
	"MsgAccountDeposit per escrow, n=1, escrow with its own deposit, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                   300_000,
	"MsgAccountDeposit per escrow, n=2, escrow with its own deposit, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                   380_000,
	"MsgAccountDeposit per escrow, n=8, escrow with its own deposit, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                   910_000,
	"MsgAccountDeposit per escrow, n=16, escrow with its own deposit, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":                  1_600_000,
	"MsgAccountDeposit per escrow, n=1, escrow with its own deposit and 31 of others, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":  430_000,
	"MsgAccountDeposit per escrow, n=2, escrow with its own deposit and 31 of others, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":  660_000,
	"MsgAccountDeposit per escrow, n=8, escrow with its own deposit and 31 of others, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant":  2_010_000,
	"MsgAccountDeposit per escrow, n=16, escrow with its own deposit and 31 of others, a declared replica, MsgExec of a delegated key, its first tx, HostingExecAuthorization, heaviest budget path, feegrant": 3_810_000,
	"MsgMintACT, while the request of another account is pending":                                                                                                                                              140_000,
	"MsgCloseDeployment per deployment, probe, n=1, escrow with its own deposit":                                                                                                                               450_000,
	"MsgCloseDeployment per deployment, probe, n=1, escrow with its own deposit and 31 of others":                                                                                                              1_230_000,
}

// fundWorld builds the escrows and the swap of a row on a replicaWorld.
type fundWorld struct {
	*replicaWorld
}

// prepaidLeases makes n deployments of replicas prepaid for 30 days at the maximum price, a bid of the provider i on
// the deployment i and the n leases, and returns the deployments and their bids.
func (w *fundWorld) prepaidLeases(n int) ([]dv1.DeploymentID, []mv1.BidID) {
	w.t.Helper()

	ids := make([]dv1.DeploymentID, n)
	msgs := make([]sdk.Msg, n)

	for i := range ids {
		ids[i] = w.nextID()
		create := w.createDeployment(ids[i])
		create.Deposit.Amount = sdk.NewInt64Coin(xs3v1.ReplicaDenom, fundPrepay)
		msgs[i] = create
	}

	w.c.mustHandle(w.exec(msgs...))

	bids := make([]mv1.BidID, n)

	for i, id := range ids {
		on, err := w.bidsOn(id, []int{i})
		require.NoError(w.t, err)

		bids[i] = on[0]
	}

	w.leases(bids)

	return ids, bids
}

// escrow returns the escrow account of the deployment id.
func (w *fundWorld) escrow(id dv1.DeploymentID) etypes.Account {
	w.t.Helper()

	account, err := w.c.app.Keepers.Aura.Escrow.GetAccount(w.c.ctx(), id.ToEscrowAccountID())
	require.NoError(w.t, err)

	return account
}

// healthySwaps lets x/bme take a swap of AKT to ACT: a healthy oracle price of AKT of 1.5 and a vault of twice as
// much uakt as uact in supply, worth three times the ACT, so the end blocker lifts the circuit breaker of the genesis
// of the app (collateral ratio 0).
func (w *fundWorld) healthySwaps() {
	w.t.Helper()

	c := w.c
	id := oraclev1.DataID{Denom: sdkutil.DenomAkt, BaseDenom: sdkutil.DenomUSD}
	price := sdkmath.LegacyMustNewDecFromStr("1.5")
	oracle := c.app.Keepers.Aura.Oracle

	require.NoError(w.t, oracle.SetAggregatedPrice(c.ctx(), id, oraclev1.AggregatedPrice{
		Denom: sdkutil.DenomAkt, TWAP: price, MedianPrice: price, MinPrice: price, MaxPrice: price, Timestamp: c.ctx().BlockTime(),
	}))
	require.NoError(w.t, oracle.SetPriceHealth(c.ctx(), id, oraclev1.PriceHealth{Denom: sdkutil.DenomAkt, IsHealthy: true, HasMinSources: true, DeviationOk: true}))

	supply := c.app.Keepers.Cosmos.Bank.GetSupply(c.ctx(), sdkutil.DenomUact)
	require.NoError(w.t, c.app.Keepers.Cosmos.Bank.MintCoins(c.ctx(), bmetypes.ModuleName, sdk.NewCoins(sdk.NewCoin(sdkutil.DenomUakt, supply.Amount.MulRaw(2)))))
	require.NoError(w.t, c.app.Keepers.Aura.Bme.EndBlocker(c.ctx()))

	status, err := c.app.Keepers.Aura.Bme.GetMintStatus(c.ctx())
	require.NoError(w.t, err)
	require.Equal(w.t, bmetypes.MintStatusHealthy, status)
}

// newFundRig builds the state before the step of the row and the transaction of the step; check runs the checks of
// the state after the delivery.
func newFundRig(t *testing.T, tc fundGasCase) (r *bucketRig, check func()) {
	t.Helper()

	w := &fundWorld{replicaWorld: newReplicaWorld(t, 32*replicaTiB, max(tc.n, 1))}
	c := w.c
	r = &bucketRig{c: c, key: w.identity.org.key}
	hosted := w.identity.org.hosted

	// The prepays and the top-ups of the row, and the reserve of the declared replica (the price of 432 000 blocks at
	// the maximum price, as fundPrepay), so the balance keeps the length it has before the reserve is taken.
	require.NoError(t, fund(c.ctx(), c.app, hosted, sdk.NewCoins(sdk.NewInt64Coin(xs3v1.ReplicaDenom, int64(tc.n)*(fundPrepay+fundTopUp)+fundPrepay))))

	var delegation hostingDelegation
	if tc.delegated {
		delegation = c.delegateHosting(w.identity)
	}

	switch tc.step {
	case fundSwap:
		w.healthySwaps()

		// Another account has requested a swap that waits for the mint epoch.
		other := sdk.AccAddress(newKey("fund-swapper").PubKey().Address())
		require.NoError(t, fund(c.ctx(), c.app, other, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, fundSwapAmount))))
		c.mustHandle(&bmetypes.MsgMintACT{Owner: other.String(), To: other.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUakt, fundSwapAmount)})

		require.NoError(t, fund(c.ctx(), c.app, hosted, sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, fundSwapAmount))))
		akt := c.balance(hosted, sdkutil.DenomUakt)

		pending, err := c.app.Keepers.Aura.Bme.HasPendingFrom(c.ctx(), hosted.String())
		require.NoError(t, err)
		require.False(t, pending)

		r.msg = w.exec(&bmetypes.MsgMintACT{Owner: hosted.String(), To: hosted.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUakt, fundSwapAmount)})

		check = func() {
			pending, err := c.app.Keepers.Aura.Bme.HasPendingFrom(c.ctx(), hosted.String())
			require.NoError(t, err)
			require.True(t, pending, "the swap waits for the next mint epoch")

			pending, err = c.app.Keepers.Aura.Bme.HasPendingFrom(c.ctx(), other.String())
			require.NoError(t, err)
			require.True(t, pending, "the other request was still pending")
			require.Equal(t, akt-fundSwapAmount, c.balance(hosted, sdkutil.DenomUakt))
		}

	case fundDeposit, fundClose:
		ids, bids := w.prepaidLeases(tc.n)

		// The first lease carries a replica of the bucket, whose reserve the funds of the organization in xs3 hold.
		if tc.step == fundDeposit {
			c.mustHandle(w.exec(w.declare(leaseOf(bids[0]))))

			replicas := w.replicas()
			require.Len(t, replicas, 1)
			require.True(t, replicas[0].Reserve.IsPositive())
		}

		// The other depositors, each with one deposit into every escrow.
		others := make([]sdk.AccAddress, 0, fundOthers)

		if tc.others {
			for k := range fundOthers {
				other := sdk.AccAddress(newKey(fmt.Sprintf("fund-depositor-%d", k)).PubKey().Address())
				require.NoError(t, fund(c.ctx(), c.app, other, uact(int64(tc.n)*fundTopUp)))
				others = append(others, other)

				for _, id := range ids {
					c.mustHandle(&escrowv1.MsgAccountDeposit{
						Signer: other.String(), ID: id.ToEscrowAccountID(),
						Deposit: deposit.Deposit{Amount: sdk.NewInt64Coin(xs3v1.ReplicaDenom, fundTopUp), Sources: deposit.Sources{deposit.SourceBalance}},
					})
				}
			}
		}

		entries := 1 + len(others)

		for _, id := range ids {
			account := w.escrow(id)
			require.Equal(t, etypes.StateOpen, account.State.State)
			require.Len(t, account.State.Deposits, entries)
			require.Equal(t, hosted.String(), account.State.Deposits[0].Owner, "the deposit of the deployment comes first")
		}

		msgs := make([]sdk.Msg, tc.n)

		for i, id := range ids {
			if tc.step == fundDeposit {
				msgs[i] = &escrowv1.MsgAccountDeposit{
					Signer: hosted.String(), ID: id.ToEscrowAccountID(),
					Deposit: deposit.Deposit{Amount: sdk.NewInt64Coin(xs3v1.ReplicaDenom, fundTopUp), Sources: deposit.Sources{deposit.SourceBalance}},
				}
			} else {
				msgs[i] = &dvbeta.MsgCloseDeployment{ID: id}
			}
		}

		r.msg = w.exec(msgs...)

		if tc.delegated {
			r.key, r.granter, r.msg = delegation.key, delegation.granter, delegation.exec(r.msg)
		}

		act := c.balance(hosted, xs3v1.ReplicaDenom)
		before := make([]int64, len(others))

		for k, other := range others {
			before[k] = c.balance(other, xs3v1.ReplicaDenom)
		}

		var used int64
		if tc.delegated {
			used = c.used(delegation.budget)
		}

		check = func() {
			if tc.step == fundDeposit {
				for _, id := range ids {
					account := w.escrow(id)
					require.Equal(t, etypes.StateOpen, account.State.State)
					require.Len(t, account.State.Deposits, entries+1, "the deposit is one more entry")
					require.Equal(t, hosted.String(), account.State.Deposits[entries].Owner)
				}

				require.Equal(t, act-int64(tc.n)*fundTopUp, c.balance(hosted, xs3v1.ReplicaDenom))

				if tc.delegated {
					require.Equal(t, used+int64(tc.n)*fundTopUp, c.used(delegation.budget), "the deposits are charged to the budget")
				}

				return
			}

			// The closing pays every entry back to its depositor: the others in full, since the lease drew from the
			// deposit of the deployment first, and the rest of that deposit to the hosting account.
			for i, id := range ids {
				d, found := c.app.Keepers.Aura.Deployment.GetDeployment(c.ctx(), id)
				require.True(t, found)
				require.Equal(t, dv1.DeploymentClosed, d.State)

				lease, found := c.app.Keepers.Aura.Market.GetLease(c.ctx(), bids[i].LeaseID())
				require.True(t, found)
				require.Equal(t, mv1.LeaseClosed, lease.State)

				account := w.escrow(id)
				require.Equal(t, etypes.StateClosed, account.State.State)
				require.Empty(t, account.State.Deposits)
			}

			for k, other := range others {
				require.Equal(t, before[k]+int64(tc.n)*fundTopUp, c.balance(other, xs3v1.ReplicaDenom), "depositor %d is paid back", k)
			}

			require.Greater(t, c.balance(hosted, xs3v1.ReplicaDenom), act, "the rest of the prepay comes back")
		}
	}

	// The active key of the organization has signed before: its public key is on the account and its sequence is 1.
	// A delegated key signs for the first time, so the ante handler writes its public key, the heavier case.
	accounts := c.app.Keepers.Cosmos.Acct
	account := accounts.GetAccount(c.ctx(), sdk.AccAddress(w.identity.org.key.PubKey().Address()))
	require.NotNil(t, account)
	require.NoError(t, account.SetPubKey(w.identity.org.key.PubKey()))
	require.NoError(t, account.SetSequence(1))
	accounts.SetAccount(c.ctx(), account)

	return r, check
}

func TestXs3BucketFundGas_Table(t *testing.T) {
	var table strings.Builder

	cases := fundGasCases()

	width := 0
	for _, tc := range cases {
		width = max(width, len(tc.row()))
	}

	fmt.Fprintf(&table, "\n%-*s %9s %9s %9s %9s\n", width, "case", "simulated", "delivered", "message", "limit")

	type result struct{ simulated, delivered uint64 }

	results := map[string]result{}

	for _, tc := range cases {
		r, check := newFundRig(t, tc)
		msg := r.messageGas(t)
		simulated, delivered := r.simulatedAndDelivered(t)

		check()

		results[tc.row()] = result{simulated, delivered}
		fmt.Fprintf(&table, "%-*s %9d %9d %9d %9d\n", width, tc.row(), simulated, delivered, msg, gasLimitOf(max(simulated, delivered)))
	}

	t.Log(table.String())

	for _, tc := range cases {
		m := results[tc.row()]
		limit, ok := fundGasLimits[tc.row()]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", tc.row(), gasLimitOf(max(m.simulated, m.delivered)))
		require.Less(t, max(m.simulated, m.delivered), limit, "row %q: the gas reached its limit", tc.row())
	}
}
