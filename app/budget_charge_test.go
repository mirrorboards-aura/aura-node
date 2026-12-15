package app_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	simtestutil "github.com/cosmos/cosmos-sdk/testutil/sims"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/stretchr/testify/require"

	sdkmath "cosmossdk.io/math"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	deposit "github.com/mirrorboards-aura/aura-chain-sdk/go/node/types/deposit/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	budgetkeeper "github.com/mirrorboards-aura/aura-node-modules/budget/keeper"
	aura "github.com/mirrorboards-aura/aura-node/app"
)

// The tests of budget spending run whole transactions through the ante handler, the messages and the post
// handler of the app (BU-30, BU-31, ID-80): a signed transaction goes to BaseApp.SimDeliver, the same
// runTx that DeliverTx uses, so the decorator, the post handler and the revert of a failed one are the
// ones of the node.

const settlement = "uact"

// organization is an identity of the tests with its keys and the hosting account.
type organization struct {
	name   string
	key    cryptotypes.PrivKey
	addr   sdk.AccAddress
	id     uint64
	hosted sdk.AccAddress
}

// spendChain is an app with the organization acme-corp, a grantee that sends transactions for it and the
// bookkeeping of the transactions it sends.
type spendChain struct {
	t       *testing.T
	app     *aura.AuraApp
	acme    organization
	grantee cryptotypes.PrivKey
	to      sdk.AccAddress
	queries budgetv1.QueryServer
	// txGas is the gas limit of the transactions that buildTx makes; gasLimitOfTx when it is 0. A row that needs
	// more than gasLimitOfTx (the full escrows of the teardown table) sets it: the test app sets no block max_gas
	// (InitChain sets no consensus params), while a real network takes it from its genesis (K-58).
	txGas uint64
}

func newKey(seed string) cryptotypes.PrivKey { return secp256k1.GenPrivKeyFromSecret([]byte(seed)) }

func newSpendChain(t *testing.T) *spendChain {
	t.Helper()

	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))

	_, err := app.FinalizeBlock(&abci.RequestFinalizeBlock{Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()})
	require.NoError(t, err)

	c := &spendChain{
		t: t, app: app, grantee: newKey("grantee"), to: sdk.AccAddress(newKey("to").PubKey().Address()),
		queries: budgetkeeper.NewQueryServerImpl(app.Keepers.Aura.Budget),
	}
	c.acme = c.organization("acme-corp")

	require.NoError(t, fund(c.ctx(), app, sdk.AccAddress(c.grantee.PubKey().Address()), sdk.NewCoins(sdk.NewInt64Coin(settlement, 10))))

	return c
}

func (c *spendChain) ctx() sdk.Context { return c.app.GetContextForFinalizeBlock(nil) }

// organization creates an identity of name, whose control and active key is a new key.
func (c *spendChain) organization(name string) organization {
	c.t.Helper()

	key := newKey(name)
	addr := sdk.AccAddress(key.PubKey().Address())

	params, err := c.app.Keepers.Aura.Identity.Params(c.ctx())
	require.NoError(c.t, err)

	price, deposit, err := params.NamePrice(name)
	require.NoError(c.t, err)
	require.NoError(c.t, fund(c.ctx(), c.app, addr, sdk.NewCoins(price).Add(deposit)))
	require.NoError(c.t, c.handle(&identityv1.MsgCreateIdentity{ControlKey: addr.String(), Name: name, ActiveKey: addr.String()}))

	identity, err := c.app.Keepers.Aura.Identity.IdentityByName(c.ctx(), name)
	require.NoError(c.t, err)

	return organization{name: name, key: key, addr: addr, id: identity.Id, hosted: c.app.Keepers.Aura.Identity.HostingAccount(identity.Id)}
}

// handle sends msg to its handler without the ante and post handlers, to set the chain up.
func (c *spendChain) handle(msg sdk.Msg) error {
	c.t.Helper()

	handler := c.app.MsgServiceRouter().Handler(msg)
	require.NotNil(c.t, handler, "%T", msg)

	_, err := handler(c.ctx(), msg)

	return err
}

func (c *spendChain) mustHandle(msg sdk.Msg) {
	c.t.Helper()
	require.NoError(c.t, c.handle(msg))
}

// service creates a service of org, paying the deposit from its hosting account, and returns its id.
func (c *spendChain) service(org organization, name string) uint64 {
	c.t.Helper()

	params, err := c.app.Keepers.Aura.Service.Params(c.ctx())
	require.NoError(c.t, err)
	require.NoError(c.t, fund(c.ctx(), c.app, org.hosted, sdk.NewCoins(params.ServiceDeposit)))

	msg := &servicev1.MsgCreateService{Signer: org.addr.String(), Name: name, Kind: servicev1.KindXagent, CapabilitiesHash: make([]byte, servicev1.CapabilitiesHashLength)}
	resp, err := c.app.MsgServiceRouter().Handler(msg)(c.ctx(), msg)
	require.NoError(c.t, err)

	var created servicev1.MsgCreateServiceResponse
	require.NoError(c.t, c.app.AppCodec().Unmarshal(resp.MsgResponses[0].Value, &created))

	return created.ServiceId
}

// budgets makes a root of the total limit root for acme, a child of the share share under it, and attaches
// service to the child; it returns the identifiers of the root and the child.
func (c *spendChain) budgets(root int64, share uint32, subject uint64) (rootID, childID uint64) { //nolint:unparam // every test funds the root budget with 1_000, the parameter documents the amount
	c.t.Helper()

	signer := c.acme.addr.String()
	c.mustHandle(&budgetv1.MsgSetBudget{Signer: signer, Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, root)}}, Gateways: []uint64{99}})
	c.mustHandle(&budgetv1.MsgCreateBudget{Signer: signer, ParentId: 1, Share: share})
	c.mustHandle(&budgetv1.MsgAttach{Signer: signer, Subject: serviceSubject(subject), BudgetId: 2, Gateways: []uint64{99}})

	return 1, 2
}

func serviceSubject(id uint64) budgetv1.Subject {
	return budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_SERVICE, Id: id}
}

// used returns the used amount of the total counter of budget id.
func (c *spendChain) used(id uint64) int64 {
	c.t.Helper()

	resp, err := c.queries.Budget(c.ctx(), &budgetv1.QueryBudgetRequest{BudgetId: id})
	require.NoError(c.t, err)

	for _, counter := range resp.View.Budget.Counters {
		if counter.Kind == budgetv1.RuleKind_RULE_KIND_TOTAL {
			return counter.Used.Amount.Int64()
		}
	}

	return 0
}

func (c *spendChain) balance(addr sdk.AccAddress, denom string) int64 {
	return c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), addr, denom).Amount.Int64()
}

// setHosted sets the hosting account of org to exactly coins.
func (c *spendChain) setHosted(org organization, coins sdk.Coins) {
	c.t.Helper()

	bank := c.app.Keepers.Cosmos.Bank
	have := bank.GetAllBalances(c.ctx(), org.hosted)

	if !have.IsZero() {
		require.NoError(c.t, bank.SendCoinsFromAccountToModule(c.ctx(), org.hosted, "mint", have))
		require.NoError(c.t, bank.BurnCoins(c.ctx(), "mint", have))
	}

	if !coins.IsZero() {
		require.NoError(c.t, fund(c.ctx(), c.app, org.hosted, coins))
	}
}

func uact(n int64) sdk.Coins { return sdk.NewCoins(sdk.NewInt64Coin(settlement, n)) }

// hostingExec is MsgHostingExec of org with the messages msgs.
func hostingExec(t *testing.T, org organization, msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	t.Helper()

	anys := make([]*codectypes.Any, len(msgs))

	for i, msg := range msgs {
		packed, err := codectypes.NewAnyWithValue(msg)
		require.NoError(t, err)

		anys[i] = packed
	}

	return &identityv1.MsgHostingExec{Signer: org.addr.String(), IdentityId: org.id, Msgs: anys}
}

// send is the MsgSend of the hosting account of org to c.to.
func (c *spendChain) send(org organization, coins sdk.Coins) sdk.Msg {
	return banktypes.NewMsgSend(org.hosted, c.to, coins)
}

// exec is MsgExec of the grantee with msgs.
func (c *spendChain) exec(msgs ...sdk.Msg) *authz.MsgExec {
	c.t.Helper()

	exec := authz.NewMsgExec(sdk.AccAddress(c.grantee.PubKey().Address()), msgs)

	return &exec
}

// grant gives the grantee of c a grant of org on MsgHostingExec.
func (c *spendChain) grant(org organization, auth authz.Authorization) {
	c.t.Helper()
	require.NoError(c.t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), sdk.AccAddress(c.grantee.PubKey().Address()), org.addr, auth, nil))
}

// sendsMoney is the HostingExecAuthorization that lets MsgSend through, to subject when it is not nil.
func sendsMoney(subject *budgetv1.Subject) *identityv1.HostingExecAuthorization {
	return &identityv1.HostingExecAuthorization{MsgTypeUrls: []string{sdk.MsgTypeURL(&banktypes.MsgSend{})}, BudgetSubject: subject}
}

// deliver signs msgs with key and delivers them as a transaction through the whole pipeline of the app.
func (c *spendChain) deliver(key cryptotypes.PrivKey, msgs ...sdk.Msg) error {
	c.t.Helper()

	return c.deliverSigned([]cryptotypes.PrivKey{key}, msgs...)
}

// deliverSigned is deliver for a transaction with several signers, in the order of their first message.
func (c *spendChain) deliverSigned(keys []cryptotypes.PrivKey, msgs ...sdk.Msg) error {
	c.t.Helper()

	numbers := make([]uint64, len(keys))
	sequences := make([]uint64, len(keys))

	for i, key := range keys {
		account := c.app.Keepers.Cosmos.Acct.GetAccount(c.ctx(), sdk.AccAddress(key.PubKey().Address()))
		require.NotNil(c.t, account, "the signer has an account")

		numbers[i], sequences[i] = account.GetAccountNumber(), account.GetSequence()
	}

	tx, err := simtestutil.GenSignedMockTx(rand.New(rand.NewSource(1)), c.app.TxConfig(), msgs, sdk.Coins{}, 5_000_000, "aura-1", numbers, sequences, keys...) //nolint:gosec // G404: deterministic simulation randomness
	require.NoError(c.t, err)

	_, _, err = c.app.SimDeliver(c.app.TxConfig().TxEncoder(), tx)

	return err
}

// BU-30: a spend within the limit passes, the fall of the hosting account is charged to the budget of the
// subject of the grant and to its parents, and the budget invariants hold.
func TestBudgetSpend_WithinTheLimitCountsOnTheWholePath(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	c.setHosted(c.acme, uact(1_000))
	c.grant(c.acme, sendsMoney(&subject))

	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(300))))))

	require.EqualValues(t, 700, c.balance(c.acme.hosted, settlement))
	require.EqualValues(t, 300, c.balance(c.to, settlement))
	require.EqualValues(t, 300, c.used(child))
	require.EqualValues(t, 300, c.used(root))

	// A second spend counts on top of the first, up to the room of the child, 500.
	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(200))))))
	require.EqualValues(t, 500, c.used(child))
	require.EqualValues(t, 500, c.used(root))
	require.NoError(t, c.app.Keepers.Aura.Budget.CheckInvariants(c.ctx()))
}

// BU-30: a spend above the room reverts the whole transaction, the messages of the other signers in it
// included, and changes no counter; the room of the subject, not of the root, decides.
func TestBudgetSpend_AboveTheLimitRevertsTheWholeTransaction(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	c.setHosted(c.acme, uact(1_000))
	c.grant(c.acme, sendsMoney(&subject))

	granteeAddr := sdk.AccAddress(c.grantee.PubKey().Address())
	granteeBefore := c.balance(granteeAddr, settlement)

	// The room of the child is 500: the spend of 501 fails after its messages ran, and the plain MsgSend
	// of the grantee in the same transaction goes with it.
	err := c.deliver(c.grantee,
		banktypes.NewMsgSend(granteeAddr, c.to, uact(3)),
		c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(501)))),
	)
	require.ErrorIs(t, err, budgetv1.ErrBudgetExceeded)

	require.EqualValues(t, 1_000, c.balance(c.acme.hosted, settlement), "the hosting account kept its money")
	require.Zero(t, c.balance(c.to, settlement), "no message of the transaction took effect")
	require.Equal(t, granteeBefore, c.balance(granteeAddr, settlement))
	require.Zero(t, c.used(child))
	require.Zero(t, c.used(root))

	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(500))))), "exactly the room passes")
	require.NoError(t, c.app.Keepers.Aura.Budget.CheckInvariants(c.ctx()))
}

// BU-30, ID-80, ID-82: the budget_subject of the grant names the path. A grant without a subject, and a
// GenericAuthorization, charge the root; a HostingExecAuthorization and a PlanAuthorization with a subject
// charge the path of the subject.
func TestBudgetSpend_TheSubjectOfTheGrantNamesThePath(t *testing.T) {
	sendType := sdk.MsgTypeURL(&banktypes.MsgSend{})

	for name, build := range map[string]struct {
		auth     func(subject budgetv1.Subject) authz.Authorization
		onChild  bool
		sendType string
	}{
		"hosting exec with a subject": {auth: func(s budgetv1.Subject) authz.Authorization { return sendsMoney(&s) }, onChild: true},
		"hosting exec without one":    {auth: func(budgetv1.Subject) authz.Authorization { return sendsMoney(nil) }},
		"plan with a subject": {auth: func(s budgetv1.Subject) authz.Authorization {
			return &identityv1.PlanAuthorization{MsgTypeUrl: identityv1.HostingExecTypeURL, Count: 1, InnerMsgTypeUrls: []string{sendType}, BudgetSubject: &s}
		}, onChild: true},
		"plan without one": {auth: func(budgetv1.Subject) authz.Authorization {
			return &identityv1.PlanAuthorization{MsgTypeUrl: identityv1.HostingExecTypeURL, Count: 1, InnerMsgTypeUrls: []string{sendType}}
		}},
		"generic": {auth: func(budgetv1.Subject) authz.Authorization {
			return authz.NewGenericAuthorization(identityv1.HostingExecTypeURL)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newSpendChain(t)
			agent := c.service(c.acme, "agent")
			root, child := c.budgets(1_000, 50, agent)

			c.setHosted(c.acme, uact(1_000))
			c.grant(c.acme, build.auth(serviceSubject(agent)))

			require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(100))))))

			require.EqualValues(t, 100, c.used(root), "the root is on every path")

			if build.onChild {
				require.EqualValues(t, 100, c.used(child))
			} else {
				require.Zero(t, c.used(child))
			}
		})
	}
}

// BU-30: a subject of another organization reverts the transaction, since it would charge a foreign path.
func TestBudgetSpend_AForeignSubjectRevertsTheTransaction(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	c.budgets(1_000, 50, agent)

	other := c.organization("other-corp")
	foreign := c.service(other, "foreign")
	subject := serviceSubject(foreign)

	c.setHosted(c.acme, uact(1_000))
	c.grant(c.acme, sendsMoney(&subject))

	err := c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(10)))))
	require.ErrorIs(t, err, budgetv1.ErrSubjectNotInOrganization)
	require.EqualValues(t, 1_000, c.balance(c.acme.hosted, settlement))
}

// BU-13, BU-30: an organization without a budget limits nothing in the settlement denomination, and a
// subject without an attachment spends on the path of the root.
func TestBudgetSpend_WithoutABudgetOrAPathNothingIsBlocked(t *testing.T) {
	c := newSpendChain(t)
	bot := c.service(c.acme, "bot")
	subject := serviceSubject(bot)

	c.setHosted(c.acme, uact(1_000))
	c.grant(c.acme, sendsMoney(&subject))

	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(900))))), "no budgets at all")
	require.EqualValues(t, 900, c.balance(c.to, settlement))

	// A root appears: the subject without an attachment spends within the root, and not above it.
	c.mustHandle(&budgetv1.MsgSetBudget{Signer: c.acme.addr.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 50)}}, Gateways: []uint64{99}})
	require.ErrorIs(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(51))))), budgetv1.ErrBudgetExceeded)
	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(50))))))
	require.EqualValues(t, 50, c.used(1))
}

// BU-30, BU-31: a fall in another denomination reverts the transaction always, with and without a budget.
func TestBudgetSpend_AnotherDenominationIsRefused(t *testing.T) {
	for _, withBudget := range []bool{false, true} {
		c := newSpendChain(t)

		if withBudget {
			c.mustHandle(&budgetv1.MsgSetBudget{Signer: c.acme.addr.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1_000)}}, Gateways: []uint64{99}})
		}

		akt := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100))
		c.setHosted(c.acme, akt)
		c.grant(c.acme, sendsMoney(nil))

		err := c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, akt))))
		require.ErrorIs(t, err, budgetv1.ErrUnbudgetedSpend, "budget %v", withBudget)
		require.EqualValues(t, 100, c.balance(c.acme.hosted, sdkutil.DenomUakt))
	}
}

// ID-80: MsgHostingExec signed directly by the active key is not subject to the budgets, even above the
// room of the root, and the counters do not move.
func TestBudgetSpend_ADirectHostingExecIsNotBudgeted(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)

	c.setHosted(c.acme, uact(5_000))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.addr, uact(1)))

	require.NoError(t, c.deliver(c.acme.key, hostingExec(t, c.acme, c.send(c.acme, uact(5_000)))))
	require.EqualValues(t, 5_000, c.balance(c.to, settlement))
	require.Zero(t, c.used(root))
}

// BU-31: a transaction in which one organization has two MsgExec{MsgHostingExec}, or one and a direct
// MsgHostingExec, is refused with ErrAmbiguousCharge; two organizations, one each, are allowed and are
// measured apart.
func TestBudgetSpend_AnAmbiguousTransactionIsRefused(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)
	other := c.organization("other-corp")

	c.setHosted(c.acme, uact(1_000))
	c.setHosted(other, uact(1_000))
	c.grant(c.acme, sendsMoney(nil))
	c.grant(other, sendsMoney(nil))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.addr, uact(1)))

	one := func() sdk.Msg { return hostingExec(t, c.acme, c.send(c.acme, uact(10))) }

	require.ErrorIs(t, c.deliver(c.grantee, c.exec(one()), c.exec(one())), budgetv1.ErrAmbiguousCharge, "two MsgExec")
	require.ErrorIs(t, c.deliverSigned([]cryptotypes.PrivKey{c.grantee, c.acme.key}, c.exec(one()), one()), budgetv1.ErrAmbiguousCharge, "a MsgExec and a direct one")
	require.EqualValues(t, 1_000, c.balance(c.acme.hosted, settlement))

	// Two organizations: each has its own account and its own measure; only acme has a budget.
	require.NoError(t, c.deliver(c.grantee, c.exec(one()), c.exec(hostingExec(t, other, c.send(other, uact(700))))))
	require.EqualValues(t, 10, c.used(root))
	require.EqualValues(t, 300, c.balance(other.hosted, settlement))
}

// BU-30, BU-31: MsgExec inside MsgExec, at any depth, is measured and charged like the first level.
func TestBudgetSpend_ANestedMsgExecIsCharged(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	// The grantee passes the messages to a second grantee, which holds the grant of the organization.
	second := newKey("second")
	secondAddr := sdk.AccAddress(second.PubKey().Address())
	require.NoError(t, fund(c.ctx(), c.app, secondAddr, uact(1)))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), secondAddr, c.acme.addr, sendsMoney(&subject), nil))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), sdk.AccAddress(c.grantee.PubKey().Address()), secondAddr,
		authz.NewGenericAuthorization(sdk.MsgTypeURL(&authz.MsgExec{})), nil))

	c.setHosted(c.acme, uact(1_000))

	innerExec := authz.NewMsgExec(secondAddr, []sdk.Msg{hostingExec(t, c.acme, c.send(c.acme, uact(400)))})

	require.NoError(t, c.deliver(c.grantee, c.exec(&innerExec)))
	require.EqualValues(t, 400, c.used(child))
	require.EqualValues(t, 400, c.used(root))

	innerExec = authz.NewMsgExec(secondAddr, []sdk.Msg{hostingExec(t, c.acme, c.send(c.acme, uact(101)))})
	require.ErrorIs(t, c.deliver(c.grantee, c.exec(&innerExec)), budgetv1.ErrBudgetExceeded)
	require.EqualValues(t, 400, c.used(child))
}

// BU-30: money that moves to a funds holder is not spent: the deposit of a bucket leaves the hosting
// account and is kept for the organization by xs3, so a budget with no room still lets it through.
func TestBudgetSpend_ADepositIsNotASpend(t *testing.T) {
	c := newSpendChain(t)
	c.mustHandle(&budgetv1.MsgSetBudget{Signer: c.acme.addr.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1)}}, Gateways: []uint64{99}})

	params, err := c.app.Keepers.Aura.Xs3.Params(c.ctx())
	require.NoError(t, err)

	c.setHosted(c.acme, sdk.NewCoins(params.BucketDeposit))
	c.grant(c.acme, &identityv1.HostingExecAuthorization{MsgTypeUrls: []string{sdk.MsgTypeURL(&xs3v1.MsgCreateBucket{})}})

	create := &xs3v1.MsgCreateBucket{
		Signer: c.acme.hosted.String(), IdentityId: c.acme.id, Name: "docs", Custody: identityv1.Custody_CUSTODY_PLATFORM,
		XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: false}, MinCopies: 1,
	}

	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, create))))
	require.True(t, c.app.Keepers.Cosmos.Bank.GetAllBalances(c.ctx(), c.acme.hosted).IsZero(), "the deposit left the account")
	require.Zero(t, c.used(1), "and was not charged")
}

// execAs is MsgExec of grantee with msgs.
func execAs(grantee sdk.AccAddress, msgs ...sdk.Msg) *authz.MsgExec {
	exec := authz.NewMsgExec(grantee, msgs)

	return &exec
}

// BU-30 "at any depth": the active key A is the grantee of its own MsgExec (no grant to read), and a
// grantee G that holds a GenericAuthorization on MsgExec from A wraps it. The spending is charged to the
// root, the subject of a grant without one, and a spend above the room of the root reverts.
func TestBudgetSpend_ASelfMsgExecInsideAGrantedOneIsCharged(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)

	c.setHosted(c.acme, uact(5_000))
	c.grant(c.acme, authz.NewGenericAuthorization(sdk.MsgTypeURL(&authz.MsgExec{})))

	self := func(n int64) sdk.Msg { return execAs(c.acme.addr, hostingExec(t, c.acme, c.send(c.acme, uact(n)))) }

	require.ErrorIs(t, c.deliver(c.grantee, c.exec(self(3_000))), budgetv1.ErrBudgetExceeded)
	require.EqualValues(t, 5_000, c.balance(c.acme.hosted, settlement))
	require.Zero(t, c.used(root))

	require.NoError(t, c.deliver(c.grantee, c.exec(self(400))))
	require.EqualValues(t, 400, c.used(root))
	require.Zero(t, c.used(child), "a grant without a subject is the root")
}

// BU-30: two levels of wrapping above the self MsgExec: the grant that authorizes the spend is the one of
// the second grantee on MsgExec, a GenericAuthorization, so the root is charged, although the same grantee
// holds a grant on MsgHostingExec that names the subject of the service.
func TestBudgetSpend_AGenericGrantOnMsgExecChargesTheRootAtAnyDepth(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	second := newKey("second")
	secondAddr := sdk.AccAddress(second.PubKey().Address())
	first := sdk.AccAddress(c.grantee.PubKey().Address())
	require.NoError(t, fund(c.ctx(), c.app, secondAddr, uact(1)))

	generic := authz.NewGenericAuthorization(sdk.MsgTypeURL(&authz.MsgExec{}))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), first, secondAddr, generic, nil))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), secondAddr, c.acme.addr, generic, nil))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), secondAddr, c.acme.addr, sendsMoney(&subject), nil))

	c.setHosted(c.acme, uact(5_000))

	wrapped := func(n int64) sdk.Msg {
		return execAs(secondAddr, execAs(c.acme.addr, hostingExec(t, c.acme, c.send(c.acme, uact(n)))))
	}

	require.NoError(t, c.deliver(c.grantee, c.exec(wrapped(400))))
	require.EqualValues(t, 400, c.used(root))
	require.Zero(t, c.used(child), "the grant on MsgHostingExec does not authorize the spend, the one on MsgExec does")
	require.ErrorIs(t, c.deliver(c.grantee, c.exec(wrapped(601))), budgetv1.ErrBudgetExceeded)
	require.EqualValues(t, 400, c.used(root))
}

// BU-30: the subject of a grant on MsgHostingExec that does not authorize the spend is not read: a stopped
// subject there does not stop a spend that the GenericAuthorization on MsgExec authorizes and charges to
// the root.
func TestBudgetSpend_TheSubjectOfAnUnusedGrantOnMsgHostingExecIsNotRead(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	c.mustHandle(&budgetv1.MsgStopSubject{Signer: c.acme.addr.String(), Subject: subject})
	c.setHosted(c.acme, uact(5_000))
	c.grant(c.acme, authz.NewGenericAuthorization(sdk.MsgTypeURL(&authz.MsgExec{})))
	c.grant(c.acme, sendsMoney(&subject))

	self := execAs(c.acme.addr, hostingExec(t, c.acme, c.send(c.acme, uact(100))))

	require.NoError(t, c.deliver(c.grantee, c.exec(self)))
	require.EqualValues(t, 100, c.used(root))
}

// BU-31: a MsgGrant beside a charge, whose granter is the active key in upper case bech32, is the same
// address, so the ambiguity is refused as for the lower case one.
func TestBudgetSpend_AnUpperCaseGranterBesideAChargeIsAmbiguous(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)
	grantee := sdk.AccAddress(c.grantee.PubKey().Address())

	c.setHosted(c.acme, uact(5_000))
	c.grant(c.acme, sendsMoney(nil))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.addr, uact(1)))

	regrant, err := authz.NewMsgGrant(c.acme.addr, grantee, sendsMoney(&subject), nil)
	require.NoError(t, err)

	regrant.Granter = strings.ToUpper(regrant.Granter)

	err = c.deliverSigned([]cryptotypes.PrivKey{c.grantee, c.acme.key}, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(600)))), regrant)
	require.ErrorIs(t, err, budgetv1.ErrAmbiguousCharge)
	require.Zero(t, c.used(root))
	require.Zero(t, c.used(child))
}

// ID-80: a MsgHostingExec in a self MsgExec with no grant above it is signed by its key, like a direct
// one, and is not charged.
func TestBudgetSpend_ASelfMsgExecWithNoGrantAboveIsNotCharged(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)

	c.setHosted(c.acme, uact(5_000))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.addr, uact(1)))

	require.NoError(t, c.deliver(c.acme.key, execAs(c.acme.addr, hostingExec(t, c.acme, c.send(c.acme, uact(2_000))))))
	require.EqualValues(t, 2_000, c.balance(c.to, settlement))
	require.Zero(t, c.used(root))

	// It still counts as a MsgExec{MsgHostingExec} of the organization for BU-31.
	c.grant(c.acme, sendsMoney(nil))

	one := func() sdk.Msg { return hostingExec(t, c.acme, c.send(c.acme, uact(10))) }
	err := c.deliverSigned([]cryptotypes.PrivKey{c.acme.key, c.grantee}, execAs(c.acme.addr, one()), c.exec(one()))
	require.ErrorIs(t, err, budgetv1.ErrAmbiguousCharge)
}

// BU-31: the MsgHostingExec of one organization repeated in one MsgExec are one measure, charged once for
// their sum, not an ambiguity.
func TestBudgetSpend_TwoHostingExecInOneMsgExecAreMeasuredOnce(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	_, child := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)

	c.setHosted(c.acme, uact(1_000))
	c.grant(c.acme, sendsMoney(&subject))

	spend := func(n int64) sdk.Msg { return hostingExec(t, c.acme, c.send(c.acme, uact(n))) }

	require.ErrorIs(t, c.deliver(c.grantee, c.exec(spend(300), spend(300))), budgetv1.ErrBudgetExceeded)
	require.NoError(t, c.deliver(c.grantee, c.exec(spend(200), spend(200))))
	require.EqualValues(t, 400, c.used(child))
}

// BU-31: the decorator reads the grant before the messages, so a MsgGrant or MsgRevoke of the active key of
// an organization beside its MsgExec{MsgHostingExec} is refused, whether it stands beside the MsgExec or
// inside any MsgExec.
func TestBudgetSpend_AGrantChangeBesideAChargeIsRefused(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)
	subject := serviceSubject(agent)
	grantee := sdk.AccAddress(c.grantee.PubKey().Address())

	c.setHosted(c.acme, uact(5_000))
	c.grant(c.acme, sendsMoney(nil))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.addr, uact(1)))

	spend := func() sdk.Msg { return c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(10)))) }

	regrant, err := authz.NewMsgGrant(c.acme.addr, grantee, sendsMoney(&subject), nil)
	require.NoError(t, err)

	revoke := authz.NewMsgRevoke(c.acme.addr, grantee, identityv1.HostingExecTypeURL)
	keys := []cryptotypes.PrivKey{c.grantee, c.acme.key}

	require.ErrorIs(t, c.deliverSigned(keys, spend(), regrant), budgetv1.ErrAmbiguousCharge, "a grant beside it")
	require.ErrorIs(t, c.deliverSigned(keys, spend(), &revoke), budgetv1.ErrAmbiguousCharge, "a revoke beside it")
	require.ErrorIs(t, c.deliverSigned(keys, spend(), execAs(c.acme.addr, execAs(c.acme.addr, regrant))), budgetv1.ErrAmbiguousCharge, "a grant inside MsgExec")

	// The grant of another granter does not matter, and neither does one beside nothing charged.
	other := newKey("other")
	otherAddr := sdk.AccAddress(other.PubKey().Address())
	require.NoError(t, fund(c.ctx(), c.app, otherAddr, uact(1)))

	foreign, err := authz.NewMsgGrant(otherAddr, grantee, sendsMoney(nil), nil)
	require.NoError(t, err)
	require.NoError(t, c.deliverSigned([]cryptotypes.PrivKey{c.grantee, other}, spend(), foreign))
	require.EqualValues(t, 10, c.used(root))

	require.NoError(t, c.deliver(c.acme.key, regrant))
}

// BU-31: x/gov runs the messages of a proposal in the EndBlocker, outside the post handler, so a
// MsgHostingExec at any depth in the body of a MsgSubmitProposal is refused.
func TestBudgetSpend_AMsgHostingExecInAProposalIsRefused(t *testing.T) {
	c := newSpendChain(t)
	c.budgets(1_000, 50, c.service(c.acme, "agent"))
	c.setHosted(c.acme, uact(1_000))

	gov := authtypes.NewModuleAddress(govtypes.ModuleName)
	proposer := sdk.AccAddress(c.grantee.PubKey().Address())
	deposit := sdk.NewCoins(sdk.NewInt64Coin("uakt", 100_000))
	require.NoError(t, fund(c.ctx(), c.app, proposer, deposit))

	hosting := func() sdk.Msg { return hostingExec(t, c.acme, c.send(c.acme, uact(10))) }

	for name, body := range map[string]sdk.Msg{
		"in MsgExec":         execAs(gov, hosting()),
		"in two MsgExec":     execAs(gov, execAs(gov, hosting())),
		"directly":           hosting(),
		"two in one MsgExec": execAs(gov, hosting(), hosting()),
	} {
		proposal, err := govv1.NewMsgSubmitProposal([]sdk.Msg{body}, deposit, proposer.String(), "", "t", "s", false)
		require.NoError(t, err)
		require.ErrorIs(t, c.deliver(c.grantee, proposal), budgetv1.ErrAmbiguousCharge, name)
	}
}

// BU-30: the spending is measured for each inner message, so a refund of an escrow in one message does
// not offset the withdrawal of another: the net fall of the transaction is 0, yet the send is charged and
// refused by the limit of the root.
func TestBudgetSpend_ARefundDoesNotOffsetASendInAnotherMessage(t *testing.T) {
	c := newSpendChain(t)
	c.mustHandle(&budgetv1.MsgSetBudget{Signer: c.acme.addr.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1)}}, Gateways: []uint64{99}})
	c.setHosted(c.acme, uact(1_000))

	// The active key funded the escrow of a deployment of the hosting account directly, so its close refunds
	// the 1000 uact to the account.
	did := dv1.DeploymentID{Owner: c.acme.hosted.String(), DSeq: 7}
	require.NoError(t, c.app.Keepers.Aura.Deployment.Create(c.ctx(), dv1.Deployment{ID: did, State: dv1.DeploymentActive}, nil))
	eid := escrowid.Account{Scope: escrowid.ScopeDeployment, XID: fmt.Sprintf("%s/%d", c.acme.hosted, 7)}
	require.NoError(t, c.app.Keepers.Aura.Escrow.AccountCreate(c.ctx(), eid, c.acme.hosted, []etypes.Depositor{{
		Owner: c.acme.hosted.String(), Height: c.ctx().BlockHeight(), Source: deposit.SourceBalance, Balance: sdk.NewDecCoinFromCoin(sdk.NewCoin(settlement, sdkmath.NewInt(1_000))),
	}}))
	require.Zero(t, c.balance(c.acme.hosted, settlement))

	c.grant(c.acme, &identityv1.HostingExecAuthorization{MsgTypeUrls: []string{sdk.MsgTypeURL(&dtypes.MsgCloseDeployment{}), sdk.MsgTypeURL(&banktypes.MsgSend{})}})

	err := c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, &dtypes.MsgCloseDeployment{ID: did}, c.send(c.acme, uact(1_000)))))
	require.ErrorIs(t, err, budgetv1.ErrBudgetExceeded)
	require.Zero(t, c.balance(c.to, settlement), "the transaction reverted")
	require.Zero(t, c.used(1))
}

// BU-31: the queue of the decorator and the MsgHostingExec that the handler runs are in the same order, so
// each spend lands on its organization, whatever the order and the nesting of the MsgExec and also with a
// MsgHostingExec that is not charged running first.
func TestBudgetSpend_TheQueueFollowsTheOrderOfExecution(t *testing.T) {
	c := newSpendChain(t)
	c.budgets(1_000, 50, c.service(c.acme, "agent")) // budgets 1 and 2

	other := c.organization("other-corp")
	c.mustHandle(&budgetv1.MsgSetBudget{Signer: other.addr.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1_000)}}, Gateways: []uint64{99}})

	const acmeRoot, otherRoot = 1, 3

	c.grant(c.acme, sendsMoney(nil))
	c.grant(other, sendsMoney(nil))
	require.NoError(t, fund(c.ctx(), c.app, other.addr, uact(1)))

	second := newKey("second")
	secondAddr := sdk.AccAddress(second.PubKey().Address())
	first := sdk.AccAddress(c.grantee.PubKey().Address())
	generic := authz.NewGenericAuthorization(sdk.MsgTypeURL(&authz.MsgExec{}))
	require.NoError(t, fund(c.ctx(), c.app, secondAddr, uact(1)))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), first, secondAddr, generic, nil))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), secondAddr, c.acme.addr, sendsMoney(nil), nil))
	require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), secondAddr, other.addr, sendsMoney(nil), nil))

	acme := func(n int64) sdk.Msg { return hostingExec(t, c.acme, c.send(c.acme, uact(n))) }
	others := func(n int64) sdk.Msg { return hostingExec(t, other, c.send(other, uact(n))) }

	c.setHosted(c.acme, uact(5_000))
	c.setHosted(other, uact(5_000))

	cases := map[string]struct {
		keys []cryptotypes.PrivKey
		msgs []sdk.Msg
	}{
		"acme first":          {[]cryptotypes.PrivKey{c.grantee}, []sdk.Msg{c.exec(acme(100)), c.exec(others(50))}},
		"other first":         {[]cryptotypes.PrivKey{c.grantee}, []sdk.Msg{c.exec(others(50)), c.exec(acme(100))}},
		"nested, other first": {[]cryptotypes.PrivKey{c.grantee}, []sdk.Msg{c.exec(execAs(secondAddr, others(50)), execAs(secondAddr, acme(100)))}},
		"a self-execution that is not charged first": {
			[]cryptotypes.PrivKey{other.key, c.grantee},
			[]sdk.Msg{execAs(other.addr, others(50)), c.exec(acme(100))},
		},
	}
	for name, tc := range cases {
		before := [2]int64{c.used(acmeRoot), c.used(otherRoot)}
		require.NoError(t, c.deliverSigned(tc.keys, tc.msgs...), name)

		expectOther := int64(50)
		if name == "a self-execution that is not charged first" {
			expectOther = 0 // signed by its key, not charged (ID-80)
		}

		require.Equal(t, before[0]+100, c.used(acmeRoot), name)
		require.Equal(t, before[1]+expectOther, c.used(otherRoot), name)
	}
}

// ID-73, ID-36, BU-30: a stranger's MsgSend of a foreign denomination to the predicted hosting address
// before MsgCreateIdentity (the address is predictable) leaves the coin there: a grant of a budget does not
// send it out (ErrDenomNotAccepted), and it blocks neither the deletion nor the IDENTITY takeover.
func TestBudgetSpend_AStrangersSendBeforeTheIdentityExistsStaysOnTheAccount(t *testing.T) {
	foreign := sdk.NewCoins(sdk.NewInt64Coin("ufoo", 1_000))
	predicted := func(c *spendChain) uint64 { return c.acme.id + 1 }

	send := func(c *spendChain) {
		stranger := sdk.AccAddress(newKey("stranger").PubKey().Address())
		require.NoError(t, fund(c.ctx(), c.app, stranger, foreign))
		require.NoError(t, c.handle(banktypes.NewMsgSend(stranger, identityv1.HostingAccountAddress(predicted(c)), foreign)))
	}

	t.Run("the grant does not send it out and the deletion goes through", func(t *testing.T) {
		c := newSpendChain(t)
		send(c)

		other := c.organization("other-corp")
		require.Equal(t, predicted(c), other.id)
		require.EqualValues(t, 1_000, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), other.hosted, "ufoo").Amount.Int64())

		c.grant(other, sendsMoney(nil))
		err := c.deliver(c.grantee, c.exec(hostingExec(t, other, banktypes.NewMsgSend(other.hosted, c.to, foreign))))
		require.ErrorIs(t, err, identityv1.ErrDenomNotAccepted)
		require.EqualValues(t, 1_000, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), other.hosted, "ufoo").Amount.Int64())

		c.mustHandle(&identityv1.MsgDeleteIdentity{Signer: other.addr.String(), IdentityId: other.id})
	})

	t.Run("the IDENTITY takeover goes through", func(t *testing.T) {
		c := newSpendChain(t)
		send(c)

		other := c.organization("other-corp")
		require.Equal(t, predicted(c), other.id)

		buyer := sdk.AccAddress(newKey("buyer").PubKey().Address())
		refund := sdk.AccAddress(newKey("refund").PubKey().Address())
		mode := identityv1.TransferMode_TRANSFER_MODE_IDENTITY

		c.mustHandle(&identityv1.MsgOfferKey{
			Signer: other.addr.String(), IdentityId: other.id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
			Key: buyer.String(), TransferMode: mode, RefundAddress: refund.String(),
		})
		c.mustHandle(&identityv1.MsgAcceptKey{
			Key: buyer.String(), Name: "other-corp", Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
			TransferMode: mode, RefundAddress: refund.String(),
		})
	})
}

// ID-73, BU-30: a foreign denomination that reached the hosting account before the identity existed stays
// there: a grant of a budget does not send it out (ErrDenomNotAccepted), also when it is the only coin
// that a message sends, and the two denominations go out as before.
func TestBudgetSpend_AForeignDenominationDoesNotLeaveTheHostingAccount(t *testing.T) {
	c := newSpendChain(t)
	agent := c.service(c.acme, "agent")
	root, _ := c.budgets(1_000, 50, agent)

	foreign := sdk.NewInt64Coin("ufoo", 5)
	c.setHosted(c.acme, uact(5_000))
	require.NoError(t, fund(c.ctx(), c.app, c.acme.hosted, sdk.NewCoins(foreign)))
	c.grant(c.acme, sendsMoney(nil))

	require.ErrorIs(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, sdk.NewCoins(foreign))))), identityv1.ErrDenomNotAccepted)
	require.EqualValues(t, 5, c.app.Keepers.Cosmos.Bank.GetBalance(c.ctx(), c.acme.hosted, "ufoo").Amount.Int64())

	require.NoError(t, c.deliver(c.grantee, c.exec(hostingExec(t, c.acme, c.send(c.acme, uact(100))))))
	require.EqualValues(t, 100, c.used(root))
}
