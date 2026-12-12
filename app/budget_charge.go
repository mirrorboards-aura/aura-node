package app

import (
	"context"
	"time"

	errorsmod "cosmossdk.io/errors"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-node/util/msgwalk"
)

// The spending of a budget grant is measured by three parts that share the plan of a transaction (BU-30,
// BU-31, ID-80): the ante decorator MessageTreeDecorator rejects the messages of ID-67 inside another
// message, reads the grants of the MsgHostingExec under a MsgExec, refuses an ambiguous transaction and
// queues the organization and the subject of each charged MsgHostingExec in the order in which the
// handler runs them; the hook BudgetMeasureHook, which the handler
// of MsgHostingExec calls around each inner message, adds the fall of the money of the organization at that
// message to the sum of its entry of the queue; the post handler charges the sums to the budget. The charge
// is written in the same branch as the messages, so a spend above the limit reverts the whole transaction
// with its messages. The state of the measure lives in the context of the transaction, in chargeRun.

// AuthzGrants is the part of the authz keeper that the decorator reads.
type AuthzGrants interface {
	GetAuthorization(ctx context.Context, grantee, granter sdk.AccAddress, msgType string) (authz.Authorization, *time.Time)
}

// Balances is the part of the bank keeper that measures the hosting account: one balance of one
// denomination, since the account holds only two (ID-73).
type Balances interface {
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
}

// BondDenom is the part of the staking keeper that names the second denomination of the hosting account.
type BondDenom interface {
	BondDenom(ctx context.Context) (string, error)
}

// OrganizationFunds is the part of the identity keeper that sums the money of the funds holders (ID-81).
type OrganizationFunds interface {
	OrganizationFunds(ctx context.Context, id uint64) (sdk.Coins, error)
}

// Charger is the part of the budget keeper that the post handler calls (BU-30): the charge and the
// settlement_denom of the pricing module (PR-4) that it charges in.
type Charger interface {
	SettlementDenom(ctx context.Context) (string, error)
	Charge(ctx context.Context, organizationID uint64, subject *budgetv1.Subject, amount sdk.Coin) error
}

// BudgetSpending are the keepers of the decorator and the post handler of budget spending.
type BudgetSpending struct {
	Authz   AuthzGrants
	Bank    Balances
	Funds   OrganizationFunds
	Budget  Charger
	Staking BondDenom
}

func (s BudgetSpending) validate() error {
	if s.Authz == nil || s.Bank == nil || s.Funds == nil || s.Budget == nil || s.Staking == nil {
		return errorsmod.Wrap(sdkerrors.ErrLogic, "the keepers of budget spending are required for the ante builder")
	}

	return nil
}

// measured is a charged MsgHostingExec: the organization, the subject whose path the spending charges
// (nil for the root), the money of the organization before the message in progress and the sum of the
// falls of its messages (BU-30, BU-31).
type measured struct {
	organization uint64
	subject      *budgetv1.Subject
	before       sdk.Coins
	spent        sdk.Coins
}

// chargeRun is the state of the measure of one transaction, which the decorator puts in its context: the
// queue of the charged MsgHostingExec in the order of the walk, which is the order in which the messages
// run, and the entry of the MsgHostingExec in progress. The context of a transaction is not shared, and
// CheckTx, DeliverTx and a simulation each build their own.
type chargeRun struct {
	queue   []*measured
	next    int
	current *measured
}

type chargeRunKey struct{}

// runOf returns the run of the transaction of ctx, nil when it has no charged MsgHostingExec.
func runOf(ctx context.Context) *chargeRun {
	run, _ := sdk.UnwrapSDKContext(ctx).Value(chargeRunKey{}).(*chargeRun)

	return run
}

// MessageTreeDecorator is the one ante decorator that walks the messages of a transaction and the messages
// they carry, at any depth, with msgwalk (BU-31), in one pass:
//
//   - ID-67: it rejects with identity ErrNotAllowed a message of the closed list inside another message:
//     authz MsgExec, gov MsgSubmitProposal or MsgHostingExec. The module that handles such a message cannot
//     tell that authz carried it, since MsgExec calls its handler with the granter as the signer, so the node
//     does. A message of the list at the top of the transaction is signed by its key, and passes.
//   - BU-30, BU-31: for each MsgHostingExec inside a MsgExec it finds the nearest MsgExec above it whose
//     grantee is not the granter (a self-execution authorizes nothing), at any depth, reads that grant and
//     queues the organization and the subject of the grant (the root when it has none, as
//     GenericAuthorization has none). It refuses with ErrAmbiguousCharge a transaction in which one
//     organization has more than one MsgExec{MsgHostingExec}, or one and a direct MsgHostingExec, or one and
//     a MsgGrant or MsgRevoke of its active key, or a MsgHostingExec in the body of a proposal of x/gov. A
//     MsgHostingExec signed directly, or only inside self-executions, is not charged (ID-80).
//
// It stands after the fee, the signatures and the sequence, so only a transaction with valid signatures
// makes it read a grant, and the fee is not a spend. It measures nothing itself: BudgetMeasureHook measures
// the money around each inner message.
type MessageTreeDecorator struct {
	registry codectypes.InterfaceRegistry
	spending BudgetSpending
}

// NewMessageTreeDecorator returns the decorator of ID-67 and BU-31.
func NewMessageTreeDecorator(registry codectypes.InterfaceRegistry, spending BudgetSpending) MessageTreeDecorator {
	return MessageTreeDecorator{registry: registry, spending: spending}
}

// treeNode is a message of the walk: its type URL, the frame of a MsgExec (nil for other messages), whether the message
// is a proposal of x/gov, and whether it lies in the body of one at any depth.
type treeNode struct {
	typeURL    string
	exec       *execFrame
	proposal   bool
	inProposal bool
}

// execFrame is a MsgExec above the message that the walk is at: its grantee and the organizations whose
// MsgHostingExec it carries directly (a transaction may carry a MsgHostingExec of one organization once
// in a MsgExec, so a repeat in the same MsgExec is the same measure).
type execFrame struct {
	grantee sdk.AccAddress
	seen    map[uint64]bool
}

// AnteHandle plans the charges of the transaction and passes the plan on in the context.
func (d MessageTreeDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	t := &txTree{
		execs:    make(map[uint64]bool),
		direct:   make(map[uint64]bool),
		signers:  make(map[uint64]string),
		granters: make(map[string]bool),
	}

	err := msgwalk.Walk(d.registry, tx.GetMsgs(), func(msg sdk.Msg, depth int) error {
		if depth > 0 && mustBeSignedDirectly(msg) {
			return identityv1.ErrNotAllowed.Wrapf("%s must be signed by its key, not sent inside another message (ID-67)", sdk.MsgTypeURL(msg))
		}

		node, err := d.nodeOf(msg)
		if err != nil {
			return err
		}

		if depth > 0 {
			above := t.nodes[depth-1]
			node.inProposal = above.inProposal || above.proposal
		}

		t.nodes = append(t.nodes[:depth], node)

		switch m := msg.(type) {
		case *authz.MsgGrant:
			t.granters[addressKey(m.Granter)] = true
		case *authz.MsgRevoke:
			t.granters[addressKey(m.Granter)] = true
		case *identityv1.MsgHostingExec:
			return d.visitHosting(ctx, m, depth, t)
		}

		return nil
	})
	if err != nil {
		return ctx, err
	}

	if err := t.refuseAmbiguity(); err != nil {
		return ctx, err
	}

	if len(t.plan) > 0 {
		ctx = ctx.WithValue(chargeRunKey{}, &chargeRun{queue: t.plan})
	}

	return next(ctx, tx, simulate)
}

// txTree is what the walk of one transaction collects.
type txTree struct {
	nodes    []treeNode        // nodes[d] is the message at depth d, the last of each depth
	plan     []*measured       // the charged MsgHostingExec, in the order of the walk, one entry each
	execs    map[uint64]bool   // organizations with a MsgExec{MsgHostingExec}
	direct   map[uint64]bool   // organizations with a direct MsgHostingExec
	signers  map[uint64]string // the active key of each organization of execs
	granters map[string]bool   // the granters of every MsgGrant and MsgRevoke
}

// refuseAmbiguity refuses what the decorator cannot attribute to one grant (BU-31): a direct
// MsgHostingExec, or a MsgGrant or MsgRevoke of the active key, beside a MsgExec{MsgHostingExec} of the
// organization.
func (t *txTree) refuseAmbiguity() error {
	for organization := range t.execs {
		if t.direct[organization] {
			return errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has a MsgExec{MsgHostingExec} and a direct MsgHostingExec (BU-31)", organization)
		}

		if t.granters[t.signers[organization]] {
			return errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has a MsgExec{MsgHostingExec} and a MsgGrant or MsgRevoke of its active key, which the grant of the charge would not follow (BU-31)", organization)
		}
	}

	return nil
}

// addressKey returns the key of a bech32 address in a set of addresses: the decoded address, so that
// the same address in upper case, which authz accepts, is the same key. An address that does not decode
// stays the text it is; its message is refused by ValidateBasic or by its handler (BU-31).
func addressKey(bech32 string) string {
	address, err := sdk.AccAddressFromBech32(bech32)
	if err != nil {
		return bech32
	}

	return address.String()
}

// nodeOf returns the node of a message: the frame of a MsgExec, and whether it is a proposal.
func (d MessageTreeDecorator) nodeOf(msg sdk.Msg) (treeNode, error) {
	_, proposal := msg.(*govv1.MsgSubmitProposal)

	frame, err := d.frameOf(msg)

	return treeNode{typeURL: sdk.MsgTypeURL(msg), exec: frame, proposal: proposal}, err
}

// frameOf returns the frame of a MsgExec, nil for any other message.
func (d MessageTreeDecorator) frameOf(msg sdk.Msg) (*execFrame, error) {
	exec, ok := msg.(*authz.MsgExec)
	if !ok {
		return nil, nil
	}

	grantee, err := sdk.AccAddressFromBech32(exec.Grantee)
	if err != nil {
		return nil, errorsmod.Wrapf(identityv1.ErrInvalidHostingMsg, "grantee: %s", err)
	}

	return &execFrame{grantee: grantee, seen: make(map[uint64]bool)}, nil
}

// visitHosting plans the charge of a MsgHostingExec at depth. One in the body of a proposal of x/gov is
// refused, since x/gov runs it in the EndBlocker, outside the post handler, so it cannot be measured. Only
// a MsgHostingExec directly in a MsgExec counts for the ambiguity of an organization once for each
// MsgExec: a second MsgExec of the organization is ambiguous, a second MsgHostingExec in the same one is
// not, and each charged one has its own entry of the queue. The charge goes to the subject of the grant
// of the nearest MsgExec above whose grantee is not the granter, at any depth (BU-30); a MsgHostingExec
// with no such MsgExec above it, only self-executions, is signed by its key and not charged (ID-80). The grant read is the one of that grantee from the signer on the type of the message that
// MsgExec carries on the path to the MsgHostingExec, so a GenericAuthorization on MsgExec above another
// MsgExec charges the root, as the spec says (BU-30).
func (d MessageTreeDecorator) visitHosting(ctx sdk.Context, hosting *identityv1.MsgHostingExec, depth int, t *txTree) error {
	if t.nodes[depth].inProposal {
		return errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has a MsgHostingExec in the body of a proposal, which x/gov runs outside the post handler (BU-31)", hosting.IdentityId)
	}

	if depth == 0 {
		t.direct[hosting.IdentityId] = true

		return nil
	}

	parent := t.nodes[depth-1].exec
	if parent == nil {
		return nil
	}

	granter, err := sdk.AccAddressFromBech32(hosting.Signer)
	if err != nil {
		return errorsmod.Wrapf(identityv1.ErrInvalidHostingMsg, "signer: %s", err)
	}

	if !parent.seen[hosting.IdentityId] {
		parent.seen[hosting.IdentityId] = true

		if t.execs[hosting.IdentityId] {
			return errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has more than one MsgExec{MsgHostingExec} (BU-31)", hosting.IdentityId)
		}

		t.execs[hosting.IdentityId] = true
		t.signers[hosting.IdentityId] = granter.String()
	}

	for i := depth - 1; i >= 0; i-- {
		frame := t.nodes[i].exec
		if frame == nil || frame.grantee.Equals(granter) {
			continue
		}

		// The grant that authorizes the message below this MsgExec is the one on the type of that message, so
		// a MsgExec of a grantee above another MsgExec reads its grant on MsgExec (one read, BU-30).
		grant, _ := d.spending.Authz.GetAuthorization(ctx, frame.grantee, granter, t.nodes[i+1].typeURL)
		t.plan = append(t.plan, &measured{organization: hosting.IdentityId, subject: subjectOf(grant)})

		return nil
	}

	return nil
}

// subjectOf returns the budget subject of a grant: that of HostingExecAuthorization and
// PlanAuthorization when they name one, nil, the root of the organization, for the others (BU-30).
func subjectOf(grant authz.Authorization) *budgetv1.Subject {
	var subject *budgetv1.Subject

	switch g := grant.(type) {
	case *identityv1.HostingExecAuthorization:
		subject = g.BudgetSubject
	case *identityv1.PlanAuthorization:
		subject = g.BudgetSubject
	}

	if subject == nil || subject.IsEmpty() {
		return nil
	}

	return subject
}

// moneyOf returns the balances of the hosting account of organization in the two denominations that it
// accepts, settlement_denom and the staking denomination (ID-73), plus the money of its funds holders
// (BU-30): the sum whose fall at a message is the spending of the organization. It reads two balances and
// one entry for each funds holder, a constant number (ID-36).
func (s BudgetSpending) moneyOf(ctx context.Context, organization uint64) (sdk.Coins, error) {
	held, err := s.Funds.OrganizationFunds(ctx, organization)
	if err != nil {
		return nil, err
	}

	settlement, err := s.Budget.SettlementDenom(ctx)
	if err != nil {
		return nil, err
	}

	bond, err := s.Staking.BondDenom(ctx)
	if err != nil {
		return nil, err
	}

	account := identityv1.HostingAccountAddress(organization)
	money := sdk.NewCoins(s.Bank.GetBalance(ctx, account, settlement))

	if bond != settlement {
		money = money.Add(s.Bank.GetBalance(ctx, account, bond))
	}

	return money.Add(held...), nil
}

// BudgetMeasureHook is the HostingExecHook of budget spending (BU-30, BU-31): around each inner message of
// a charged MsgHostingExec it measures the money of the organization and adds the fall to the entry of
// the queue of the transaction. A MsgHostingExec that is not the next of the queue is not charged (ID-80):
// signed directly or only inside self-executions, so it adds nothing.
type BudgetMeasureHook struct {
	spending BudgetSpending
}

// NewBudgetMeasureHook returns the hook of the measure of budget spending.
func NewBudgetMeasureHook(spending BudgetSpending) BudgetMeasureHook {
	return BudgetMeasureHook{spending: spending}
}

// BeforeHostingMsg takes the next entry of the queue when the message is the first of a MsgHostingExec of
// its organization, and measures the money of the organization.
func (h BudgetMeasureHook) BeforeHostingMsg(ctx context.Context, id uint64, index int) error {
	run := runOf(ctx)
	if run == nil {
		return nil
	}

	if index == 0 {
		run.current = nil

		if run.next < len(run.queue) && run.queue[run.next].organization == id {
			run.current = run.queue[run.next]
			run.next++
		}
	}

	if run.current == nil {
		return nil
	}

	money, err := h.spending.moneyOf(ctx, id)
	if err != nil {
		return err
	}

	run.current.before = money

	return nil
}

// AfterHostingMsg adds the fall of the money of the organization at the message to the sum of its entry.
func (h BudgetMeasureHook) AfterHostingMsg(ctx context.Context, id uint64, _ int) error {
	run := runOf(ctx)
	if run == nil || run.current == nil {
		return nil
	}

	after, err := h.spending.moneyOf(ctx, id)
	if err != nil {
		return err
	}

	run.current.spent = run.current.spent.Add(fallOf(run.current.before, after)...)

	return nil
}

// NewBudgetPostHandler returns the post handler of BU-31. It sums, for each organization, the falls that
// the hook measured at its messages. A fall in a denomination other than settlement_denom fails with
// ErrUnbudgetedSpend, the fall in settlement_denom is charged to the path of the subject with Charge,
// which fails with ErrBudgetExceeded when the path has no room and with ErrSubjectNotInOrganization when
// the subject is foreign. An error reverts the messages of the transaction. Nothing is charged when the
// messages failed, since the transaction reverts anyway.
func NewBudgetPostHandler(spending BudgetSpending) sdk.PostHandler {
	return func(ctx sdk.Context, _ sdk.Tx, _ bool, success bool) (sdk.Context, error) {
		run := runOf(ctx)
		if !success || run == nil {
			return ctx, nil
		}

		settlement, err := spending.Budget.SettlementDenom(ctx)
		if err != nil {
			return ctx, err
		}

		for _, entry := range run.queue {
			for _, coin := range entry.spent {
				if coin.Denom != settlement {
					return ctx, errorsmod.Wrapf(budgetv1.ErrUnbudgetedSpend, "organization %d spent %s (BU-30)", entry.organization, coin)
				}
			}
		}

		for _, total := range sumPerOrganization(run.queue) {
			if amount := total.spent.AmountOf(settlement); amount.IsPositive() {
				if err := spending.Budget.Charge(ctx, total.organization, total.subject, sdk.NewCoin(settlement, amount)); err != nil {
					return ctx, err
				}
			}
		}

		return ctx, nil
	}
}

// sumPerOrganization adds the spending of the entries of one organization, in the order of its first
// entry. The entries of an organization share one subject (BU-31).
func sumPerOrganization(queue []*measured) []measured {
	var totals []measured

	index := make(map[uint64]int)

	for _, entry := range queue {
		i, ok := index[entry.organization]
		if !ok {
			i = len(totals)
			index[entry.organization] = i
			totals = append(totals, measured{organization: entry.organization, subject: entry.subject})
		}

		totals[i].spent = totals[i].spent.Add(entry.spent...)
	}

	return totals
}

// fallOf returns, for each denomination, how much less after holds than before.
func fallOf(before, after sdk.Coins) sdk.Coins {
	fall := sdk.NewCoins()

	for _, coin := range before {
		if drop := coin.Amount.Sub(after.AmountOf(coin.Denom)); drop.IsPositive() {
			fall = fall.Add(sdk.NewCoin(coin.Denom, drop))
		}
	}

	return fall
}
