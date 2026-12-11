package app

import (
	"context"
	"time"

	errorsmod "cosmossdk.io/errors"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-node/util/msgwalk"
)

// The spending of a budget grant is measured by two parts that share the plan of a transaction (BU-30,
// BU-31, ID-80): the ante decorator BudgetChargeDecorator reads the grants of every MsgExec that carries
// a MsgHostingExec, refuses an ambiguous transaction and measures the money of each organization before
// the messages run; the post handler measures it again after them and charges the budget with the fall.
// The charge is written in the same branch as the messages, so a spend above the limit reverts the whole
// transaction with its messages.

// AuthzGrants is the part of the authz keeper that the decorator reads.
type AuthzGrants interface {
	GetAuthorization(ctx context.Context, grantee, granter sdk.AccAddress, msgType string) (authz.Authorization, *time.Time)
}

// Balances is the part of the bank keeper that measures the hosting account.
type Balances interface {
	GetAllBalances(ctx context.Context, addr sdk.AccAddress) sdk.Coins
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
	Authz  AuthzGrants
	Bank   Balances
	Funds  OrganizationFunds
	Budget Charger
}

func (s BudgetSpending) validate() error {
	if s.Authz == nil || s.Bank == nil || s.Funds == nil || s.Budget == nil {
		return errorsmod.Wrap(sdkerrors.ErrLogic, "the keepers of budget spending are required for the ante builder")
	}

	return nil
}

// measured is an organization of a MsgExec{MsgHostingExec}: the subject whose path the spending charges
// (nil for the root) and the money of the organization before the messages (BU-31).
type measured struct {
	organization uint64
	subject      *budgetv1.Subject
	before       sdk.Coins
}

// chargePlan is what the decorator hands to the post handler through the context of the transaction.
type chargePlan []measured

type chargePlanKey struct{}

// BudgetChargeDecorator is the ante decorator of BU-31: for each MsgHostingExec inside a MsgExec it
// finds the nearest MsgExec above it whose grantee is not the granter (a self-execution authorizes
// nothing), at any depth, reads that grant and remembers the organization, the subject of the grant
// (the root when it has none, as GenericAuthorization has none) and the money of the organization; it
// refuses with ErrAmbiguousCharge a transaction in which one organization has more than one
// MsgExec{MsgHostingExec}, or one and a direct MsgHostingExec. A MsgHostingExec signed directly, or
// only inside self-executions, is not measured (ID-80). It runs after the fee is taken, so the fee is
// not a spend.
//
// It is a decorator apart from DirectSignerDecorator (ID-67), though both walk the tree with msgwalk:
// ID-67 reads no state and must refuse before the fee, the signatures and the gas of the transaction,
// while this one must measure after the fee is taken and the sequence is set, so one decorator would
// move one of the two checks and change the order of the errors and the gas of a refused transaction.
type BudgetChargeDecorator struct {
	registry codectypes.InterfaceRegistry
	spending BudgetSpending
}

// NewBudgetChargeDecorator returns the decorator of BU-31.
func NewBudgetChargeDecorator(registry codectypes.InterfaceRegistry, spending BudgetSpending) BudgetChargeDecorator {
	return BudgetChargeDecorator{registry: registry, spending: spending}
}

// execFrame is a MsgExec above the message that the walk is at: its grantee and the organizations whose
// MsgHostingExec it carries directly (a transaction may carry a MsgHostingExec of one organization once
// in a MsgExec, so a repeat in the same MsgExec is the same measure).
type execFrame struct {
	grantee sdk.AccAddress
	seen    map[uint64]bool
}

// AnteHandle plans the charges of the transaction and passes the plan on in the context.
func (d BudgetChargeDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	execs := make(map[uint64]bool)
	direct := make(map[uint64]bool)

	var (
		plan   chargePlan
		frames []*execFrame // frames[d] is the message at depth d when it is a MsgExec, nil otherwise
	)

	err := msgwalk.Walk(d.registry, tx.GetMsgs(), func(msg sdk.Msg, depth int) error {
		frame, err := d.frameOf(msg)
		if err != nil {
			return err
		}

		frames = append(frames[:depth], frame)

		hosting, ok := msg.(*identityv1.MsgHostingExec)
		if !ok {
			return nil
		}

		if depth == 0 {
			direct[hosting.IdentityId] = true

			return nil
		}

		entry, charged, err := d.planHosting(ctx, hosting, frames[:depth], execs)
		if charged {
			plan = append(plan, entry)
		}

		return err
	})
	if err != nil {
		return ctx, err
	}

	for organization := range execs {
		if direct[organization] {
			return ctx, errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has a MsgExec{MsgHostingExec} and a direct MsgHostingExec (BU-31)", organization)
		}
	}

	if len(plan) > 0 {
		if err := d.measure(ctx, plan); err != nil {
			return ctx, err
		}

		ctx = ctx.WithValue(chargePlanKey{}, plan)
	}

	return next(ctx, tx, simulate)
}

// frameOf returns the frame of a MsgExec, nil for any other message.
func (d BudgetChargeDecorator) frameOf(msg sdk.Msg) (*execFrame, error) {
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

// planHosting plans the charge of a MsgHostingExec below the messages in ancestors (the frame of each
// depth above it). Only a MsgHostingExec directly in a MsgExec counts for the ambiguity of an
// organization: one seen there already is ambiguous. The charge goes to the subject of the grant of the
// nearest MsgExec whose grantee is not the granter, at any depth (BU-30); a MsgHostingExec with no such
// MsgExec above it, only self-executions, is signed by its key and not charged (ID-80).
func (d BudgetChargeDecorator) planHosting(ctx sdk.Context, hosting *identityv1.MsgHostingExec, ancestors []*execFrame, execs map[uint64]bool) (measured, bool, error) {
	parent := ancestors[len(ancestors)-1]
	if parent == nil || parent.seen[hosting.IdentityId] {
		return measured{}, false, nil
	}

	parent.seen[hosting.IdentityId] = true

	if execs[hosting.IdentityId] {
		return measured{}, false, errorsmod.Wrapf(budgetv1.ErrAmbiguousCharge, "organization %d has more than one MsgExec{MsgHostingExec} (BU-31)", hosting.IdentityId)
	}

	execs[hosting.IdentityId] = true

	granter, err := sdk.AccAddressFromBech32(hosting.Signer)
	if err != nil {
		return measured{}, false, errorsmod.Wrapf(identityv1.ErrInvalidHostingMsg, "signer: %s", err)
	}

	for i := len(ancestors) - 1; i >= 0; i-- {
		frame := ancestors[i]
		if frame == nil || frame.grantee.Equals(granter) {
			continue
		}

		grant, _ := d.spending.Authz.GetAuthorization(ctx, frame.grantee, granter, identityv1.HostingExecTypeURL)

		return measured{organization: hosting.IdentityId, subject: subjectOf(grant)}, true, nil
	}

	return measured{}, false, nil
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

// measure sets the money of each organization of the plan before the messages.
func (d BudgetChargeDecorator) measure(ctx sdk.Context, plan chargePlan) error {
	for i := range plan {
		money, err := d.spending.moneyOf(ctx, plan[i].organization)
		if err != nil {
			return err
		}

		plan[i].before = money
	}

	return nil
}

// moneyOf returns the balance of the hosting account of organization plus the money of its funds holders
// (BU-30): the sum whose fall in a transaction is the spending of the organization.
func (s BudgetSpending) moneyOf(ctx context.Context, organization uint64) (sdk.Coins, error) {
	held, err := s.Funds.OrganizationFunds(ctx, organization)
	if err != nil {
		return nil, err
	}

	return s.Bank.GetAllBalances(ctx, identityv1.HostingAccountAddress(organization)).Add(held...), nil
}

// NewBudgetPostHandler returns the post handler of BU-31. After the messages it measures the money of
// each organization of the plan again. A fall in a denomination other than settlement_denom fails with
// ErrUnbudgetedSpend, a fall in settlement_denom is charged to the path of the subject with Charge, which
// fails with ErrBudgetExceeded when the path has no room and with ErrSubjectNotInOrganization when the
// subject is foreign. An error reverts the messages of the transaction. Nothing is measured when the
// messages failed, since the transaction reverts anyway.
func NewBudgetPostHandler(spending BudgetSpending) sdk.PostHandler {
	return func(ctx sdk.Context, _ sdk.Tx, _ bool, success bool) (sdk.Context, error) {
		plan, _ := ctx.Value(chargePlanKey{}).(chargePlan)
		if !success || len(plan) == 0 {
			return ctx, nil
		}

		settlement, err := spending.Budget.SettlementDenom(ctx)
		if err != nil {
			return ctx, err
		}

		for _, entry := range plan {
			after, err := spending.moneyOf(ctx, entry.organization)
			if err != nil {
				return ctx, err
			}

			fall := fallOf(entry.before, after)

			for _, coin := range fall {
				if coin.Denom != settlement {
					return ctx, errorsmod.Wrapf(budgetv1.ErrUnbudgetedSpend, "organization %d spent %s (BU-30)", entry.organization, coin)
				}
			}

			if amount := fall.AmountOf(settlement); amount.IsPositive() {
				if err := spending.Budget.Charge(ctx, entry.organization, entry.subject, sdk.NewCoin(settlement, amount)); err != nil {
					return ctx, err
				}
			}
		}

		return ctx, nil
	}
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
