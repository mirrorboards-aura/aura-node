package app_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/stretchr/testify/require"

	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowmodule "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/module"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
)

// The entries of an escrow account (account.State.Deposits), by the rules of the escrow entries cut: the owner's own
// deposits from its balance merge into one entry per denomination outside the cap (R1); the owner's deposits from
// grants merge per granter (R2); a third party deposits only from its balance, in a denomination the account
// already holds, and at least the minimum (R3; grants need no minimum); the entries other than the owner's balance
// entries are capped at MaxDepositEntries (R4); the owner deposits only in the denominations of MinDeposits (R7).
// TestEscrowEntries_GrantRestore checks a behaviour that the cut leaves as it is, not a rule of the decision.

const escrowCap = 16

// escrowRig is a replicaWorld with deployments of the hosting account, the owner of their escrows, and a block
// height that the tests move.
type escrowRig struct {
	*fundWorld
	height int64
}

func newEscrowRig(t *testing.T, providers int) *escrowRig {
	t.Helper()

	w := &fundWorld{replicaWorld: newReplicaWorld(t, 10*replicaGiB, providers)}

	return &escrowRig{fundWorld: w, height: w.c.ctx().BlockHeight()}
}

func (r *escrowRig) ctx() sdk.Context { return r.c.ctx().WithBlockHeight(r.height) }

func (r *escrowRig) owner() sdk.AccAddress { return r.identity.org.hosted }

// account makes a funded account of the test.
func (r *escrowRig) account(name string, k int) sdk.AccAddress {
	r.t.Helper()

	addr := sdk.AccAddress(newKey(fmt.Sprintf("escrow-%s-%d", name, k)).PubKey().Address())
	require.NoError(r.t, fund(r.c.ctx(), r.c.app, addr, sdk.NewCoins(
		sdk.NewInt64Coin(sdkutil.DenomUact, 100_000_000), sdk.NewInt64Coin(sdkutil.DenomUakt, 100_000_000))))

	return addr
}

func (r *escrowRig) minDeposit(denom string) int64 {
	r.t.Helper()

	params, err := r.c.app.Keepers.Aura.Deployment.GetParams(r.c.ctx())
	require.NoError(r.t, err)

	coin, err := params.MinDepositFor(denom)
	require.NoError(r.t, err)

	return coin.Amount.Int64()
}

// deposit sends MsgAccountDeposit to its handler as a transaction would run it: a refused message leaves no state.
func (r *escrowRig) deposit(signer sdk.AccAddress, id dv1.DeploymentID, coin sdk.Coin, sources ...deposit.Source) error {
	r.t.Helper()

	if len(sources) == 0 {
		sources = []deposit.Source{deposit.SourceBalance}
	}

	msg := &escrowv1.MsgAccountDeposit{
		Signer: signer.String(), ID: id.ToEscrowAccountID(),
		Deposit: deposit.Deposit{Amount: coin, Sources: sources},
	}

	handler := r.c.app.MsgServiceRouter().Handler(msg)
	require.NotNil(r.t, handler)

	cached, write := r.ctx().CacheContext()
	if _, err := handler(cached, msg); err != nil {
		return err
	}

	write()

	return nil
}

func (r *escrowRig) mustDeposit(signer sdk.AccAddress, id dv1.DeploymentID, coin sdk.Coin, sources ...deposit.Source) {
	r.t.Helper()
	require.NoError(r.t, r.deposit(signer, id, coin, sources...))
}

func (r *escrowRig) refused(signer sdk.AccAddress, id dv1.DeploymentID, coin sdk.Coin, sources ...deposit.Source) {
	r.t.Helper()

	before := r.snapshot(id, signer)
	err := r.deposit(signer, id, coin, sources...)
	require.Error(r.t, err, "the deposit of %s is refused", coin)
	require.ErrorIs(r.t, err, escrowmodule.ErrInvalidDeposit)
	require.Equal(r.t, before, r.snapshot(id, signer), "a refused deposit changes nothing")
}

// snapshot is the state of the escrow account and the balances of who.
func (r *escrowRig) snapshot(id dv1.DeploymentID, who ...sdk.AccAddress) string {
	acc := r.escrow(id)
	s := acc.State.String()

	for _, addr := range who {
		s += "|" + r.c.app.Keepers.Cosmos.Bank.GetAllBalances(r.c.ctx(), addr).String()
	}

	return s
}

func (r *escrowRig) entries(id dv1.DeploymentID) []etypes.Depositor {
	return r.escrow(id).State.Deposits
}

// thirds makes n third parties, from first on, deposit the minimum in uact.
func (r *escrowRig) thirds(id dv1.DeploymentID, first, n int) { //nolint:unparam // every test starts at the first entry, the parameter documents the offset
	r.t.Helper()

	for k := first; k < first+n; k++ {
		r.mustDeposit(r.account("third", k), id, sdk.NewInt64Coin(sdkutil.DenomUact, r.minDeposit(sdkutil.DenomUact)))
	}
}

// leased makes a deployment with a lease at the price uact per block, so a settlement draws that much per block.
func (r *escrowRig) leased(price int64) (dv1.DeploymentID, mv1.LeaseID) {
	r.t.Helper()

	id := r.nextID()
	create := r.createDeployment(id)
	create.Groups[0].Resources[0].Price = sdk.NewDecCoin(sdkutil.DenomUact, sdkmath.NewInt(price))
	r.c.mustHandle(r.exec(create))

	bids, err := r.bidsOn(id, []int{0})
	require.NoError(r.t, err)
	r.leases(bids)

	return id, bids[0].LeaseID()
}

// settleAt settles the payment of the lease at the height, as a withdrawal of the provider does.
func (r *escrowRig) settleAt(lid mv1.LeaseID, height int64) {
	r.t.Helper()

	r.height = height
	require.NoError(r.t, r.c.app.Keepers.Aura.Escrow.PaymentWithdraw(r.ctx(), lid.ToEscrowPaymentID()))
}

// grant gives granter's DepositAuthorization with the limit to grantee.
func (r *escrowRig) grant(grantee, granter sdk.AccAddress, limit sdk.Coin) {
	r.t.Helper()

	expiry := r.c.ctx().BlockTime().Add(365 * 24 * time.Hour)
	auth := escrowv1.NewDepositAuthorization(escrowv1.DepositAuthorizationScopes{escrowv1.DepositScopeDeployment}, sdk.NewCoins(limit))
	require.NoError(r.t, r.c.app.Keepers.Cosmos.Authz.SaveGrant(r.c.ctx(), grantee, granter, auth, &expiry))
}

// limit is the limit left in the DepositAuthorization of granter to grantee.
func (r *escrowRig) limit(grantee, granter sdk.AccAddress) sdk.Coins {
	r.t.Helper()

	auth, _ := r.c.app.Keepers.Cosmos.Authz.GetAuthorization(r.c.ctx(), grantee, granter, sdk.MsgTypeURL(&escrowv1.MsgAccountDeposit{}))
	grant, ok := auth.(*escrowv1.DepositAuthorization)
	require.True(r.t, ok, "the grant of %s", granter)

	return grant.SpendLimits
}

func (r *escrowRig) uact(addr sdk.AccAddress) int64 {
	return r.c.balance(addr, sdkutil.DenomUact)
}

func entryIndex(entries []etypes.Depositor, owner sdk.AccAddress, source deposit.Source, denom string) int {
	for i, e := range entries {
		if e.Owner == owner.String() && e.Source == source && e.Balance.Denom == denom {
			return i
		}
	}

	return -1
}

func amountOf(e etypes.Depositor) int64 { return e.Balance.Amount.TruncateInt64() }

func ibcDenom(seed string) string {
	hash := sha256.Sum256([]byte(seed))

	return "ibc/" + strings.ToUpper(hex.EncodeToString(hash[:]))
}

func actCoin(n int64) sdk.Coin { return sdk.NewInt64Coin(sdkutil.DenomUact, n) }

// R1: the owner's top-ups from its balance merge into the entry of the creation: one entry at index 0, with the
// creation height, holding the sum.
func TestEscrowEntries_R1_OwnerDepositsMerge(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)

	created := r.entries(id)
	require.Len(t, created, 1)

	for range 3 {
		r.height += 10
		r.mustDeposit(r.owner(), id, actCoin(1_000))
	}

	entries := r.entries(id)
	require.Len(t, entries, 1, "the owner's top-ups merge into the entry of the creation")
	require.Equal(t, r.owner().String(), entries[0].Owner)
	require.Equal(t, created[0].Height, entries[0].Height, "the entry keeps the creation height")
	require.EqualValues(t, min+3_000, amountOf(entries[0]))
}

// R1: the owner's entry is outside the cap. With 16 capped entries the owner's top-up passes and merges; once a
// settlement draws the owner entry empty and removes it, the next owner deposit is appended at the end.
func TestEscrowEntries_R1_OwnerOutsideTheCap(t *testing.T) {
	r := newEscrowRig(t, 1)
	id, lid := r.leased(10_000)
	min := r.minDeposit(sdkutil.DenomUact)

	r.thirds(id, 0, escrowCap)
	r.mustDeposit(r.owner(), id, actCoin(1_000))

	entries := r.entries(id)
	require.Len(t, entries, escrowCap+1, "the owner's top-up passes with 16 capped entries and merges")
	require.Equal(t, r.owner().String(), entries[0].Owner)
	require.EqualValues(t, min+1_000, amountOf(entries[0]))

	// 51 blocks at 10 000 draw 510 000: the owner entry of 501 000 is drawn empty and removed, and 9 000 come
	// from the first third party.
	r.settleAt(lid, r.height+51)

	entries = r.entries(id)
	require.Len(t, entries, escrowCap, "the drawn-empty owner entry is removed")
	require.Equal(t, -1, entryIndex(entries, r.owner(), deposit.SourceBalance, sdkutil.DenomUact))

	r.mustDeposit(r.owner(), id, actCoin(1_000))

	entries = r.entries(id)
	require.Len(t, entries, escrowCap+1, "the owner deposit passes with 16 capped entries")
	require.Equal(t, r.owner().String(), entries[escrowCap].Owner, "a new owner entry goes to the end")
	require.EqualValues(t, 1_000, amountOf(entries[escrowCap]))
}

// R3: two deposits of the same third party merge into one entry that holds the sum.
func TestEscrowEntries_R3_ThirdPartyDepositsMerge(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	third := r.account("third", 0)

	r.mustDeposit(third, id, actCoin(min))
	r.mustDeposit(third, id, actCoin(min+5))

	entries := r.entries(id)
	require.Len(t, entries, 2, "the owner's entry and one entry of the third party")

	i := entryIndex(entries, third, deposit.SourceBalance, sdkutil.DenomUact)
	require.Equal(t, 1, i)
	require.EqualValues(t, 2*min+5, amountOf(entries[i]))
}

// R4: 16 third parties fill the cap and the 17th is refused with the state unchanged, while a top-up of an existing
// third party merges and passes.
func TestEscrowEntries_R4_Cap(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)

	r.thirds(id, 0, escrowCap)
	require.Len(t, r.entries(id), escrowCap+1)

	r.refused(r.account("third", escrowCap), id, actCoin(min))
	require.Len(t, r.entries(id), escrowCap+1)

	first := r.account("third", 0)
	r.mustDeposit(first, id, actCoin(min))

	entries := r.entries(id)
	require.Len(t, entries, escrowCap+1, "the top-up merges and needs no slot")
	require.EqualValues(t, 2*min, amountOf(entries[entryIndex(entries, first, deposit.SourceBalance, sdkutil.DenomUact)]))
}

// R3: a third party deposits at least the minimum, top-ups included: the minimum passes, one less is refused. The
// owner has no minimum.
func TestEscrowEntries_R3_Minimum(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	third := r.account("third", 0)

	r.refused(third, id, actCoin(min-1))
	r.mustDeposit(third, id, actCoin(min))
	r.refused(third, id, actCoin(min-1))
	r.mustDeposit(r.owner(), id, actCoin(1))
}

// R3: a third party deposits only in a denomination the account holds: uakt into a uact account and an IBC
// denomination are refused, uact passes.
func TestEscrowEntries_R3_Denomination(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	third := r.account("third", 0)

	ibc := ibcDenom("escrow-entries-ibc")
	require.NoError(t, fund(r.c.ctx(), r.c.app, third, sdk.NewCoins(sdk.NewInt64Coin(ibc, 10_000_000))))

	r.refused(third, id, sdk.NewInt64Coin(sdkutil.DenomUakt, r.minDeposit(sdkutil.DenomUakt)))
	r.refused(third, id, sdk.NewInt64Coin(ibc, 10_000_000))
	r.mustDeposit(third, id, actCoin(min))
}

// R3: a third party deposits from its balance alone: the source grant, alone or beside the balance, is refused and
// leaves the grant and its granter as they were.
func TestEscrowEntries_R3_Grant(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	third, granter := r.account("third", 0), r.account("granter", 0)

	r.grant(third, granter, actCoin(5*min))
	limit, balance := r.limit(third, granter), r.uact(granter)

	r.refused(third, id, actCoin(min), deposit.SourceGrant)
	r.refused(third, id, actCoin(min), deposit.SourceBalance, deposit.SourceGrant)

	require.Equal(t, limit, r.limit(third, granter), "the limit of the grant stays")
	require.Equal(t, balance, r.uact(granter), "the granter's balance stays")
}

// R2 and R4: the owner's grant deposits merge per granter and count toward the cap: with 16 capped entries a new
// third party and a new granter are refused, a top-up from the existing granter passes.
func TestEscrowEntries_R2_GrantMergeAndCap(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	g, g2 := r.account("granter", 0), r.account("granter", 1)

	r.grant(r.owner(), g, actCoin(10_000_000))
	r.mustDeposit(r.owner(), id, actCoin(1_000_000), deposit.SourceGrant)
	r.mustDeposit(r.owner(), id, actCoin(1_000_000), deposit.SourceGrant)

	entries := r.entries(id)
	require.Len(t, entries, 2, "the owner's entry and one entry of the granter")

	i := entryIndex(entries, g, deposit.SourceGrant, sdkutil.DenomUact)
	require.Equal(t, 1, i)
	require.EqualValues(t, 2_000_000, amountOf(entries[i]))

	r.thirds(id, 0, escrowCap-1)
	require.Len(t, r.entries(id), escrowCap+1, "16 capped entries: 15 third parties and the grant entry")

	r.refused(r.account("third", escrowCap), id, actCoin(min))

	r.mustDeposit(r.owner(), id, actCoin(1_000_000), deposit.SourceGrant)

	entries = r.entries(id)
	require.Len(t, entries, escrowCap+1, "the top-up from the existing granter merges")
	require.EqualValues(t, 3_000_000, amountOf(entries[entryIndex(entries, g, deposit.SourceGrant, sdkutil.DenomUact)]))

	// Only the grant of the new granter is left to use: it needs a new entry.
	require.NoError(t, r.c.app.Keepers.Cosmos.Authz.DeleteGrant(r.c.ctx(), r.owner(), g, sdk.MsgTypeURL(&escrowv1.MsgAccountDeposit{})))
	r.grant(r.owner(), g2, actCoin(10_000_000))
	r.refused(r.owner(), id, actCoin(1_000_000), deposit.SourceGrant)
}

// The closing pays the grant entry back to its granter and restores the grant to the owner, the grant that was
// used (unchanged by the cut).
func TestEscrowEntries_GrantRestore(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	g := r.account("granter", 0)

	r.grant(r.owner(), g, actCoin(2_000_000))
	balance := r.uact(g)

	r.mustDeposit(r.owner(), id, actCoin(1_000_000), deposit.SourceGrant)
	require.Equal(t, balance-1_000_000, r.uact(g))
	require.Equal(t, sdk.NewCoins(actCoin(1_000_000)), r.limit(r.owner(), g))

	r.c.mustHandle(r.exec(&dvbeta.MsgCloseDeployment{ID: id}))

	require.Equal(t, balance, r.uact(g), "the closing refunds the granter")
	require.Equal(t, sdk.NewCoins(actCoin(2_000_000)), r.limit(r.owner(), g), "and restores the grant")
}

// R1: the owner's top-up merges into index 0 beside a third party's entry, and a settlement that draws less than the
// owner entry leaves the third party's entry untouched (first in, first out by list order).
func TestEscrowEntries_R1_Order(t *testing.T) {
	r := newEscrowRig(t, 1)
	id, lid := r.leased(10_000)
	min := r.minDeposit(sdkutil.DenomUact)
	third := r.account("third", 0)

	r.mustDeposit(third, id, actCoin(min))
	r.mustDeposit(r.owner(), id, actCoin(1_000))

	entries := r.entries(id)
	require.Len(t, entries, 2)
	require.Equal(t, r.owner().String(), entries[0].Owner)
	require.EqualValues(t, min+1_000, amountOf(entries[0]))
	require.Equal(t, third.String(), entries[1].Owner)

	// 10 blocks at 10 000 draw 100 000, less than the owner entry.
	r.settleAt(lid, r.height+10)

	entries = r.entries(id)
	require.Len(t, entries, 2)
	require.EqualValues(t, min+1_000-100_000, amountOf(entries[0]))
	require.EqualValues(t, min, amountOf(entries[1]), "the entry of the third party is untouched")
}

// R7: the owner deposits only in the denominations of MinDeposits: an IBC denomination is refused, uakt into a uact
// account passes outside the cap and gives a third party the right to deposit uakt. The owner is a plain account: a
// hosting account cannot hold foreign denominations at all (ID-73).
func TestEscrowEntries_R7_OwnerDenominations(t *testing.T) {
	r := newEscrowRig(t, 0)
	minAkt := r.minDeposit(sdkutil.DenomUakt)
	ibc := ibcDenom("escrow-entries-owner-ibc")

	owner := r.account("owner", 0)
	require.NoError(t, fund(r.c.ctx(), r.c.app, owner, sdk.NewCoins(sdk.NewInt64Coin(ibc, 10_000_000))))

	create := func(seq uint64) dv1.DeploymentID {
		id := dv1.DeploymentID{Owner: owner.String(), DSeq: replicaHeight<<8 | seq}
		msg := r.createDeployment(id)
		msg.Deposit.Amount = actCoin(r.minDeposit(sdkutil.DenomUact))
		r.c.mustHandle(msg)

		return id
	}

	a, b := create(1), create(2)

	r.thirds(a, 0, escrowCap)
	r.refused(owner, a, sdk.NewInt64Coin(ibc, 1_000))

	// uakt into a uact account passes beside 16 capped entries, as an owner entry and a Funds entry of uakt.
	r.mustDeposit(owner, a, sdk.NewInt64Coin(sdkutil.DenomUakt, 1_000))

	acc := r.escrow(a)
	require.Len(t, acc.State.Deposits, escrowCap+2, "the owner's uact and uakt entries and 16 third parties")
	require.GreaterOrEqual(t, entryIndex(acc.State.Deposits, owner, deposit.SourceBalance, sdkutil.DenomUakt), 0)

	hasAkt := false
	for _, f := range acc.State.Funds {
		hasAkt = hasAkt || f.Denom == sdkutil.DenomUakt
	}

	require.True(t, hasAkt, "a Funds entry of uakt")

	// Another account: once it holds uakt, a third party deposits it while the cap has room.
	third := r.account("third", 0)
	r.refused(third, b, sdk.NewInt64Coin(sdkutil.DenomUakt, minAkt))
	r.mustDeposit(owner, b, sdk.NewInt64Coin(sdkutil.DenomUakt, 1_000))
	r.mustDeposit(third, b, sdk.NewInt64Coin(sdkutil.DenomUakt, minAkt))
	require.GreaterOrEqual(t, entryIndex(r.entries(b), third, deposit.SourceBalance, sdkutil.DenomUakt), 0)

	// The account a is full: the third party's uakt needs a new slot.
	r.refused(r.account("third", escrowCap), a, sdk.NewInt64Coin(sdkutil.DenomUakt, minAkt))
}

// With the owner paying from its balance, which is the path of x and of the hosting account, no path makes a grant
// entry in its escrow: everything a stranger controls ends in a refusal or in a balance entry of the account that
// signs. When the owner itself deposits with the source grant, a stranger's unsolicited grant to the owner may pay
// and become a {stranger, grant} entry (K-59); case f documents that.
func TestEscrowEntries_NoStrangerGrantEntry(t *testing.T) {
	r := newEscrowRig(t, 0)
	id := r.deployments(1)[0]
	min := r.minDeposit(sdkutil.DenomUact)
	stranger, g := r.account("stranger", 0), r.account("granter", 0)

	// a, b: the stranger's own deposit from a grant, alone or beside the balance.
	r.grant(stranger, g, actCoin(5*min))
	r.refused(stranger, id, actCoin(min), deposit.SourceGrant)
	r.refused(stranger, id, actCoin(min), deposit.SourceBalance, deposit.SourceGrant)

	// c: the stranger sends the deposit of G through MsgExec, with the grant G gave it.
	exec := func(sources ...deposit.Source) error {
		msg := &escrowv1.MsgAccountDeposit{
			Signer: g.String(), ID: id.ToEscrowAccountID(),
			Deposit: deposit.Deposit{Amount: actCoin(min), Sources: sources},
		}
		wrapped := authz.NewMsgExec(stranger, []sdk.Msg{msg})

		cached, write := r.ctx().CacheContext()
		handler := r.c.app.MsgServiceRouter().Handler(&wrapped)
		require.NotNil(t, handler)

		if _, err := handler(cached, &wrapped); err != nil {
			return err
		}

		write()

		return nil
	}

	before := r.snapshot(id, g, stranger)
	err := exec(deposit.SourceGrant)
	require.Error(t, err)
	require.ErrorIs(t, err, escrowmodule.ErrInvalidDeposit)
	require.Equal(t, before, r.snapshot(id, g, stranger), "a refused deposit changes nothing")

	require.NoError(t, exec(deposit.SourceBalance))

	entries := r.entries(id)
	require.Len(t, entries, 2)
	i := entryIndex(entries, g, deposit.SourceBalance, sdkutil.DenomUact)
	require.Equal(t, 1, i, "a balance entry of G")
	require.EqualValues(t, min, amountOf(entries[i]))

	// d: a stranger gives the hosting account a grant with several denominations; the owner deposits from its
	// balance, through MsgHostingExec and at the creation of a deployment.
	unsolicited := sdk.NewCoins(actCoin(10*min), sdk.NewInt64Coin(sdkutil.DenomUakt, 10*min), sdk.NewInt64Coin(ibcDenom("escrow-entries-stranger"), 10*min))
	expiry := r.c.ctx().BlockTime().Add(365 * 24 * time.Hour)
	auth := escrowv1.NewDepositAuthorization(escrowv1.DepositAuthorizationScopes{escrowv1.DepositScopeDeployment, escrowv1.DepositScopeBid}, unsolicited)
	require.NoError(t, r.c.app.Keepers.Cosmos.Authz.SaveGrant(r.c.ctx(), r.owner(), stranger, auth, &expiry))

	r.c.mustHandle(r.exec(&escrowv1.MsgAccountDeposit{
		Signer: r.owner().String(), ID: id.ToEscrowAccountID(),
		Deposit: deposit.Deposit{Amount: actCoin(min), Sources: deposit.Sources{deposit.SourceBalance}},
	}))

	created := r.deployments(1)[0]

	// e: no entry of either escrow comes from a grant, and the grant of the stranger is as it was given.
	for _, escrow := range []dv1.DeploymentID{id, created} {
		for _, e := range r.entries(escrow) {
			require.NotEqual(t, deposit.SourceGrant, e.Source, "entry of %s", e.Owner)
		}
	}

	require.Equal(t, unsolicited, r.limit(r.owner(), stranger))
	// The grant G gave the stranger is spent only by the balance MsgExec of path c, as authz does for any message.
	require.Equal(t, sdk.NewCoins(actCoin(4*min)), r.limit(stranger, g))

	// f (K-59): when the owner itself deposits with the source grant, the grants given to it are walked in granter
	// key order, unsolicited ones included, and the first with a limit pays. The owner chooses the source, not the
	// grant. The owner here is a plain account, with an unsolicited grant of a stranger that sorts before the grant
	// of the granter it means to use.
	owner := r.account("owner", 0)
	first, second := r.account("unsolicited", 0), r.account("meant", 0)

	if bytes.Compare(first, second) > 0 {
		first, second = second, first
	}

	msg := r.createDeployment(dv1.DeploymentID{Owner: owner.String(), DSeq: replicaHeight<<8 | 1})
	msg.Deposit.Amount = actCoin(min)
	r.c.mustHandle(msg)

	own := msg.ID
	r.grant(owner, first, actCoin(10*min))
	r.grant(owner, second, actCoin(10*min))

	firstBalance, secondBalance := r.uact(first), r.uact(second)
	r.mustDeposit(owner, own, actCoin(min), deposit.SourceGrant)

	entries = r.entries(own)
	require.Len(t, entries, 2)
	require.Equal(t, owner.String(), entries[0].Owner)
	require.Equal(t, first.String(), entries[1].Owner, "the grant that sorts first paid, not the one the owner meant")
	require.Equal(t, deposit.SourceGrant, entries[1].Source)
	require.EqualValues(t, min, amountOf(entries[1]))
	require.Equal(t, firstBalance-min, r.uact(first))
	require.Equal(t, secondBalance, r.uact(second), "the other granter paid nothing")
	require.Equal(t, sdk.NewCoins(actCoin(9*min)), r.limit(owner, first))
	require.Equal(t, sdk.NewCoins(actCoin(10*min)), r.limit(owner, second))
}
