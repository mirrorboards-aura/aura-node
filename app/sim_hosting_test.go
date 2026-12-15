package app_test

import (
	"fmt"
	"math/rand"
	"strings"
	"sync/atomic"

	errorsmod "cosmossdk.io/errors"
	"github.com/cosmos/cosmos-sdk/baseapp"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/simulation"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// The spending of the hosting account in the simulation (ID-73, ID-74, ID-80, BU-30, BU-31): operations that
// fund the hosting accounts of the organizations whose active key is a simulation account, send
// MsgHostingExec directly, give grants on it in a transaction of their own and spend through MsgExec of the
// grantee. The messages go through the whole pipeline of the app, the ante decorator and the post handler
// of the budget included. The budgets are made by the budget simulation, which sets a root for the same
// organizations.

const (
	opWeightHostingFund   = 80
	opWeightHostingDirect = 30
	opWeightHostingGrant  = 40
	opWeightHostingExec   = 120
	// opWeightHostingAmbiguous is rare: its transaction is always refused.
	opWeightHostingAmbiguous = 6

	hostingRoute = "hosting-sim"

	// maxHostingFund and maxHostingSpend bound the random amounts in atoms; a spend is drawn on a
	// logarithmic scale, so that some pass the limits of the random budgets (1000 to 1e9) and some do not.
	maxHostingFund  = 5_000_000
	maxHostingSpend = 3_000_000
)

// Counters of the hosting operations, printed by the tests that run the simulation.
var (
	hostingFunded    atomic.Int64
	hostingDirect    atomic.Int64
	hostingGranted   atomic.Int64
	hostingExecuted  atomic.Int64
	hostingAmbiguous atomic.Int64
	hostingCharged   atomic.Int64
	hostingRefused   = map[string]*atomic.Int64{}
	hostingRefusedOK = []struct {
		name string
		err  *errorsmod.Error
	}{
		{"budget_exceeded", budgetv1.ErrBudgetExceeded},
		{"unbudgeted_spend", budgetv1.ErrUnbudgetedSpend},
		{"subject_not_in_organization", budgetv1.ErrSubjectNotInOrganization},
		{"service_not_found", servicev1.ErrServiceNotFound},
		{"identity_not_found", identityv1.ErrIdentityNotFound},
		{"identity_deleted", identityv1.ErrIdentityDeleted},
		// The random genesis of x/bank disables the sending of some denominations.
		{"send_disabled", banktypes.ErrSendDisabled},
	}
)

func init() {
	for _, e := range hostingRefusedOK {
		hostingRefused[e.name] = new(atomic.Int64)
	}
}

// hostingReport returns the counters as a line of text.
func hostingReport() string {
	refused := make([]string, 0, len(hostingRefusedOK))

	total := int64(0)

	for _, e := range hostingRefusedOK {
		n := hostingRefused[e.name].Load()
		total += n

		refused = append(refused, fmt.Sprintf("%s=%d", e.name, n))
	}

	return fmt.Sprintf("hosting: funded=%d direct_exec=%d grants=%d exec_ok=%d budget_charged_events=%d ambiguous_refused=%d refused=%d (%s)",
		hostingFunded.Load(), hostingDirect.Load(), hostingGranted.Load(), hostingExecuted.Load(), hostingCharged.Load(), hostingAmbiguous.Load(), total, strings.Join(refused, " "))
}

// hostingOperations returns the weighted operations of the hosting account.
func hostingOperations(app *aura.AuraApp) []simtypes.WeightedOperation {
	h := hostingSim{app: app}

	return []simtypes.WeightedOperation{
		simulation.NewWeightedOperation(opWeightHostingFund, h.fund),
		simulation.NewWeightedOperation(opWeightHostingDirect, h.direct),
		simulation.NewWeightedOperation(opWeightHostingGrant, h.grant),
		simulation.NewWeightedOperation(opWeightHostingExec, h.exec),
		simulation.NewWeightedOperation(opWeightHostingAmbiguous, h.ambiguous),
	}
}

type hostingSim struct {
	app *aura.AuraApp
}

// organization is a top-level identity whose active key is a simulation account.
type hostingOrg struct {
	id      uint64
	account simtypes.Account
	hosted  sdk.AccAddress
}

func (h hostingSim) noOp(name, why string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	return simtypes.NoOpMsg(hostingRoute, name, why), nil, nil
}

func ok(name string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	return simtypes.NewOperationMsgBasic(hostingRoute, name, "", true, nil), nil, nil
}

// organizations returns the organizations of the simulation accounts, in the order of the accounts.
func (h hostingSim) organizations(ctx sdk.Context, accs []simtypes.Account) []hostingOrg {
	var orgs []hostingOrg

	for _, acc := range accs {
		identity, err := h.app.Keepers.Aura.Identity.IdentityByActiveKey(ctx, acc.Address)
		if err != nil || identity.OwnerId != 0 {
			continue
		}

		orgs = append(orgs, hostingOrg{id: identity.Id, account: acc, hosted: identityv1.HostingAccountAddress(identity.Id)})
	}

	return orgs
}

func pickOrg(r *rand.Rand, orgs []hostingOrg) (hostingOrg, bool) {
	if len(orgs) == 0 {
		return hostingOrg{}, false
	}

	return orgs[r.Intn(len(orgs))], true
}

// amount draws an amount from 1 to most on a logarithmic scale.
func amount(r *rand.Rand, most int64) int64 {
	bits := 1 + r.Intn(bitsOf(most))

	return 1 + r.Int63n(min(int64(1)<<bits, most))
}

func bitsOf(n int64) int {
	b := 0
	for ; n > 0; n >>= 1 {
		b++
	}

	return b
}

// fund puts uact (and sometimes the bond denomination) on the hosting account of an organization (ID-73).
func (h hostingSim) fund(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	const name = "hosting_fund"

	org, found := pickOrg(r, h.organizations(ctx, accs))
	if !found {
		return h.noOp(name, "no organization")
	}

	denom := settlement
	if r.Intn(5) == 0 {
		denom = sdk.DefaultBondDenom
	}

	if err := fund(ctx, h.app, org.hosted, sdk.NewCoins(sdk.NewInt64Coin(denom, amount(r, maxHostingFund)))); err != nil {
		return simtypes.NoOpMsg(hostingRoute, name, "the transfer is refused: "+err.Error()), nil, nil
	}

	hostingFunded.Add(1)

	return ok(name)
}

// innerSends returns from one to three MsgSend of the hosting account of org to random simulation accounts,
// in uact or, now and then, in the bond denomination, each within what the account holds, or nothing when
// it holds nothing.
func (h hostingSim) innerSends(r *rand.Rand, ctx sdk.Context, org hostingOrg, accs []simtypes.Account) []sdk.Msg {
	bank := h.app.Keepers.Cosmos.Bank
	left := map[string]int64{
		settlement:           bank.GetBalance(ctx, org.hosted, settlement).Amount.Int64(),
		sdk.DefaultBondDenom: bank.GetBalance(ctx, org.hosted, sdk.DefaultBondDenom).Amount.Int64(),
	}

	var msgs []sdk.Msg

	for range 1 + r.Intn(3) {
		denom := settlement
		if r.Intn(16) == 0 {
			denom = sdk.DefaultBondDenom
		}

		if left[denom] <= 0 {
			continue
		}

		n := min(amount(r, maxHostingSpend), left[denom])
		if r.Intn(6) == 0 {
			n = left[denom] // all of it
		}

		left[denom] -= n
		to, _ := simtypes.RandomAcc(r, accs)

		msgs = append(msgs, banktypes.NewMsgSend(org.hosted, to.Address, sdk.NewCoins(sdk.NewInt64Coin(denom, n))))
	}

	return msgs
}

func hostingMsg(org hostingOrg, signer sdk.AccAddress, msgs []sdk.Msg) (*identityv1.MsgHostingExec, error) {
	anys := make([]*codectypes.Any, len(msgs))

	for i, msg := range msgs {
		packed, err := codectypes.NewAnyWithValue(msg)
		if err != nil {
			return nil, err
		}

		anys[i] = packed
	}

	return &identityv1.MsgHostingExec{Signer: signer.String(), IdentityId: org.id, Msgs: anys}, nil
}

// deliver signs msgs with key and delivers them in one transaction through the whole pipeline of the
// app. It returns the result, or the error of the transaction.
func (h hostingSim) deliver(r *rand.Rand, ctx sdk.Context, key cryptotypes.PrivKey, msgs ...sdk.Msg) (*sdk.Result, error) {
	address := sdk.AccAddress(key.PubKey().Address())
	account := h.app.Keepers.Cosmos.Acct.GetAccount(ctx, address)

	tx, err := simtestutil.GenSignedMockTx(r, h.app.TxConfig(), msgs, sdk.Coins{}, 5_000_000, AppChainID,
		[]uint64{account.GetAccountNumber()}, []uint64{account.GetSequence()}, key)
	if err != nil {
		return nil, err
	}

	_, res, err := h.app.SimDeliver(h.app.TxConfig().TxEncoder(), tx)

	return res, err
}

// direct sends MsgHostingExec with the active key of an organization: no budget applies (BU-30).
func (h hostingSim) direct(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	const name = "hosting_exec_direct"

	org, found := pickOrg(r, h.organizations(ctx, accs))
	if !found {
		return h.noOp(name, "no organization")
	}

	msgs := h.innerSends(r, ctx, org, accs)
	if len(msgs) == 0 {
		return h.noOp(name, "the hosting account holds nothing")
	}

	msg, err := hostingMsg(org, org.account.Address, msgs)
	if err != nil {
		return simtypes.OperationMsg{}, nil, err
	}

	if _, err := h.deliver(r, ctx, org.account.PrivKey, msg); errorsmod.IsOf(err, banktypes.ErrSendDisabled) {
		return h.noOp(name, "the sending of a denomination is disabled")
	} else if err != nil {
		return simtypes.OperationMsg{}, nil, fmt.Errorf("direct MsgHostingExec of identity %d: %w", org.id, err)
	}

	hostingDirect.Add(1)

	return ok(name)
}

// grant gives a grantee a grant on MsgHostingExec in a transaction of its own (BU-31): a
// HostingExecAuthorization for MsgSend, with a budget subject or without, or a GenericAuthorization.
func (h hostingSim) grant(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	const name = "hosting_grant"

	org, found := pickOrg(r, h.organizations(ctx, accs))
	if !found {
		return h.noOp(name, "no organization")
	}

	grantee, _ := simtypes.RandomAcc(r, accs)
	if grantee.Address.Equals(org.account.Address) {
		return h.noOp(name, "the grantee is the granter")
	}

	var auth authz.Authorization

	if r.Intn(4) == 0 {
		auth = authz.NewGenericAuthorization(identityv1.HostingExecTypeURL)
	} else {
		subject, err := h.subject(r, ctx, org)
		if err != nil {
			return simtypes.OperationMsg{}, nil, err
		}

		auth = &identityv1.HostingExecAuthorization{MsgTypeUrls: []string{sdk.MsgTypeURL(&banktypes.MsgSend{})}, BudgetSubject: subject}
	}

	msg, err := authz.NewMsgGrant(org.account.Address, grantee.Address, auth, nil)
	if err != nil {
		return simtypes.OperationMsg{}, nil, err
	}

	if _, err := h.deliver(r, ctx, org.account.PrivKey, msg); err != nil {
		return simtypes.OperationMsg{}, nil, fmt.Errorf("MsgGrant of identity %d: %w", org.id, err)
	}

	hostingGranted.Add(1)

	return ok(name)
}

// subject returns the budget subject of a grant: none, the identity of the organization, a service of it
// or, now and then, a subject of another organization, which every spend refuses (BU-30).
func (h hostingSim) subject(r *rand.Rand, ctx sdk.Context, org hostingOrg) (*budgetv1.Subject, error) {
	switch r.Intn(5) {
	case 0:
		return nil, nil
	case 1:
		return &budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_IDENTITY, Id: org.id}, nil
	case 2:
		return &budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_IDENTITY, Id: 1 + uint64(r.Intn(8))}, nil //nolint:gosec // G115: Intn(8) is below 8, the conversion cannot overflow
	}

	gs, err := h.app.Keepers.Aura.Service.ExportGenesis(ctx)
	if err != nil {
		return nil, err
	}

	var own []uint64

	for _, service := range gs.Services {
		if service.IdentityId == org.id {
			own = append(own, service.Id)
		}
	}

	if len(own) == 0 {
		return nil, nil
	}

	return &budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_SERVICE, Id: own[r.Intn(len(own))]}, nil
}

// grantCandidate is a grant on MsgHostingExec whose granter is the active key of an organization of the
// simulation accounts and whose grantee is a simulation account.
type grantCandidate struct {
	org     hostingOrg
	grantee simtypes.Account
}

// grants returns the grant candidates of the Authz keeper, in the order it iterates them.
func (h hostingSim) grants(ctx sdk.Context, accs []simtypes.Account) []grantCandidate {
	var candidates []grantCandidate

	orgs := h.organizations(ctx, accs)

	h.app.Keepers.Cosmos.Authz.IterateGrants(ctx, func(granter, grantee sdk.AccAddress, grant authz.Grant) bool {
		auth, err := grant.GetAuthorization()
		if err != nil || auth.MsgTypeURL() != identityv1.HostingExecTypeURL {
			return false
		}

		acc, isSim := simtypes.FindAccount(accs, grantee)
		if !isSim {
			return false
		}

		for _, org := range orgs {
			if org.account.Address.Equals(granter) {
				candidates = append(candidates, grantCandidate{org, acc})
			}
		}

		return false
	})

	return candidates
}

// exec spends through MsgExec of a grantee with MsgHostingExec of the granter, the one transaction the
// budget measures (BU-30, BU-31). It picks a grant that exists, whose granter is the active key of an
// organization of the simulation accounts and whose grantee is a simulation account. The spends are
// drawn so that some exceed the budget; the transactions the chain refuses for a reason the specs name
// are counted apart, any other refusal fails the simulation.
func (h hostingSim) exec(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	const name = "hosting_exec_authz"

	candidates := h.grants(ctx, accs)

	if len(candidates) == 0 {
		return h.noOp(name, "no grant")
	}

	c := candidates[r.Intn(len(candidates))]

	msgs := h.innerSends(r, ctx, c.org, accs)
	if len(msgs) == 0 {
		return h.noOp(name, "the hosting account holds nothing")
	}

	inner, err := hostingMsg(c.org, c.org.account.Address, msgs)
	if err != nil {
		return simtypes.OperationMsg{}, nil, err
	}

	exec := authz.NewMsgExec(c.grantee.Address, []sdk.Msg{inner})

	res, err := h.deliver(r, ctx, c.grantee.PrivKey, &exec)
	if err == nil {
		hostingExecuted.Add(1)

		for _, event := range res.Events {
			if strings.HasSuffix(event.Type, "EventBudgetCharged") {
				hostingCharged.Add(1)
			}
		}

		return ok(name)
	}

	for _, e := range hostingRefusedOK {
		if errorsmod.IsOf(err, e.err) {
			hostingRefused[e.name].Add(1)

			return simtypes.NoOpMsg(hostingRoute, name, "refused: "+e.name), nil, nil
		}
	}

	return simtypes.OperationMsg{}, nil, fmt.Errorf("MsgExec of %s with MsgHostingExec of identity %d: %w", c.grantee.Address, c.org.id, err)
}

// ambiguous sends two MsgExec{MsgHostingExec} of the same organization in one transaction, which the
// decorator cannot attribute to one grant and refuses with ErrAmbiguousCharge (BU-31). Any other outcome,
// the delivery included, fails the simulation.
func (h hostingSim) ambiguous(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
	const name = "hosting_exec_ambiguous"

	candidates := h.grants(ctx, accs)
	if len(candidates) == 0 {
		return h.noOp(name, "no grant")
	}

	c := candidates[r.Intn(len(candidates))]

	execs := make([]sdk.Msg, 2)

	for i := range execs {
		msgs := h.innerSends(r, ctx, c.org, accs)
		if len(msgs) == 0 {
			return h.noOp(name, "the hosting account holds nothing")
		}

		inner, err := hostingMsg(c.org, c.org.account.Address, msgs)
		if err != nil {
			return simtypes.OperationMsg{}, nil, err
		}

		exec := authz.NewMsgExec(c.grantee.Address, []sdk.Msg{inner})
		execs[i] = &exec
	}

	_, err := h.deliver(r, ctx, c.grantee.PrivKey, execs...)
	if !errorsmod.IsOf(err, budgetv1.ErrAmbiguousCharge) {
		return simtypes.OperationMsg{}, nil, fmt.Errorf("two MsgExec{MsgHostingExec} of identity %d in one transaction: want %w, got %v", c.org.id, budgetv1.ErrAmbiguousCharge, err)
	}

	hostingAmbiguous.Add(1)

	return simtypes.NoOpMsg(hostingRoute, name, "refused: ambiguous charge"), nil, nil
}
