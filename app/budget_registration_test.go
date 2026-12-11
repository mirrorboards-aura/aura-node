package app_test

import (
	"slices"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	pricingv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/pricing/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// TestBudgetModuleIsImportedAfterIdentityServiceAndPricing checks the order of the genesis (budgets.typ
// "Stan"): the import of budget reads the organizations and settlement_denom, so it comes after identity,
// service and pricing.
func TestBudgetModuleIsImportedAfterIdentityServiceAndPricing(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))

	order := app.MM.OrderInitGenesis
	budget := slices.Index(order, budgetv1.ModuleName)
	require.GreaterOrEqual(t, budget, 0, "the budget module is in the genesis")

	for _, name := range []string{identityv1.ModuleName, servicev1.ModuleName, pricingv1.ModuleName} {
		before := slices.Index(order, name)
		require.GreaterOrEqual(t, before, 0, name)
		require.Less(t, before, budget, "%s comes before budget", name)
	}
}

// TestBudgetMessagesAndQueriesAreRegistered checks that the router of the app has a handler for each of the
// 15 messages of the module and the Query service answers: the module is registered with the Msg and
// Query services (BU-37).
func TestBudgetMessagesAndQueriesAreRegistered(t *testing.T) {
	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))

	for _, msg := range []sdk.Msg{
		&budgetv1.MsgSetBudget{}, &budgetv1.MsgCreateBudget{}, &budgetv1.MsgNarrowBudget{}, &budgetv1.MsgFreezeBudget{},
		&budgetv1.MsgUnfreezeBudget{}, &budgetv1.MsgDeleteBudget{}, &budgetv1.MsgDeleteRootBudget{}, &budgetv1.MsgAttach{},
		&budgetv1.MsgDetach{}, &budgetv1.MsgStopSubject{}, &budgetv1.MsgNarrowAttachment{}, &budgetv1.MsgRemoveGateway{},
		&budgetv1.MsgDrawBudget{}, &budgetv1.MsgSettleTranche{}, &budgetv1.MsgCancelTranche{},
	} {
		require.NotNil(t, app.MsgServiceRouter().Handler(msg), "%T", msg)
	}

	require.NotNil(t, app.GRPCQueryRouter().Route("/aura.budget.v1.Query/Room"))
	require.NotNil(t, app.GRPCQueryRouter().Route("/aura.budget.v1.Query/AttachmentsByOrganization"))
}

// TestBudgetKeeperIsRegisteredAsAHolderAndAHook checks the registration of the budget keeper (BU-34): it
// holds an organization with a budget (ID-35), and a service and an identity that are subjects of an
// attachment with gateways (SV-52); a stopped subject does not hold, and its attachment goes with the
// service (SV-54) or the identity (ID-83).
func TestBudgetKeeperIsRegisteredAsAHolderAndAHook(t *testing.T) {
	c := newPricingChain(t)
	agent := c.service("agent", servicev1.KindXagent)
	gateway := c.service("gateway", servicev1.KindXaiPublic)

	acme, err := c.app.Keepers.Aura.Identity.IdentityByName(c.ctx, "acme-corp")
	require.NoError(t, err)

	require.NoError(t, c.send(&budgetv1.MsgSetBudget{
		Signer: c.seller.String(), Rules: []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_DAY, Amount: sdk.NewInt64Coin(pricingv1.DefaultSettlementDenom, 1_000_000)}},
		Gateways: []uint64{gateway},
	}))

	subject := budgetv1.Subject{Kind: budgetv1.SubjectKind_SUBJECT_KIND_SERVICE, Id: agent}
	require.NoError(t, c.send(&budgetv1.MsgAttach{Signer: c.seller.String(), Subject: subject, BudgetId: 1, Gateways: []uint64{gateway}}))

	budgets := c.app.Keepers.Aura.Budget

	held, err := budgets.Holds(c.ctx, acme.Id)
	require.NoError(t, err)
	require.True(t, held, "the organization has a budget")

	require.ErrorIs(t, c.send(&identityv1.MsgDeleteIdentity{Signer: c.seller.String(), IdentityId: acme.Id}), identityv1.ErrIdentityHoldsObjects)
	require.ErrorIs(t, c.send(&servicev1.MsgDeleteService{Signer: c.seller.String(), ServiceId: agent}), servicev1.ErrServiceHeld)

	require.NoError(t, c.send(&budgetv1.MsgStopSubject{Signer: c.seller.String(), Subject: subject}))
	require.NoError(t, c.send(&servicev1.MsgDeleteService{Signer: c.seller.String(), ServiceId: agent}))

	_, err = budgets.ExportGenesis(c.ctx)
	require.NoError(t, err)
	require.NoError(t, budgets.CheckInvariants(c.ctx), "the hook removed the attachment of the deleted service")

	gs, err := budgets.ExportGenesis(c.ctx)
	require.NoError(t, err)
	require.Empty(t, gs.Attachments)
	require.Len(t, gs.Budgets, 1)
}

// TestBudgetChargeReadsSettlementDenomOfPricing checks that the keeper reads settlement_denom of the
// pricing keeper of the app (BU-5): an amount in another denomination is refused, one in uact charges.
func TestBudgetChargeReadsSettlementDenomOfPricing(t *testing.T) {
	c := newPricingChain(t)

	acme, err := c.app.Keepers.Aura.Identity.IdentityByName(c.ctx, "acme-corp")
	require.NoError(t, err)

	budgets := c.app.Keepers.Aura.Budget

	require.NoError(t, c.send(&budgetv1.MsgSetBudget{
		Signer: c.seller.String(),
		Rules:  []budgetv1.Rule{{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(pricingv1.DefaultSettlementDenom, 1_000)}},
	}))

	require.ErrorIs(t, budgets.Charge(c.ctx, acme.Id, nil, sdk.NewInt64Coin("uakt", 1)), budgetv1.ErrInvalidBudget)
	require.NoError(t, budgets.Charge(c.ctx, acme.Id, nil, sdk.NewInt64Coin(pricingv1.DefaultSettlementDenom, 1_000)))
	require.ErrorIs(t, budgets.Charge(c.ctx, acme.Id, nil, sdk.NewInt64Coin(pricingv1.DefaultSettlementDenom, 1)), budgetv1.ErrBudgetExceeded)
}
