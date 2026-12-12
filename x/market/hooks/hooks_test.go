package hooks_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/cosmos/cosmos-sdk/types"

	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/testutil"

	"github.com/mirrorboards-aura/aura-node/x/market/hooks"
)

// recorder counts every call that reaches the keepers behind the hooks.
type recorder struct {
	calls []string
}

type dkeeper struct {
	*recorder
	deployment dv1.Deployment
}

func (k dkeeper) GetDeployment(_ sdk.Context, id dv1.DeploymentID) (dv1.Deployment, bool) {
	k.recorder.calls = append(k.recorder.calls, "GetDeployment")

	return k.deployment, k.deployment.ID == id
}

func (k dkeeper) GetGroups(sdk.Context, dv1.DeploymentID) (dtypes.Groups, error) {
	k.recorder.calls = append(k.recorder.calls, "GetGroups")

	return nil, nil
}

func (k dkeeper) CloseDeployment(sdk.Context, dv1.Deployment) error {
	k.recorder.calls = append(k.recorder.calls, "CloseDeployment")

	return nil
}

func (k dkeeper) OnCloseGroup(sdk.Context, dtypes.Group, dtypes.Group_State) error {
	k.recorder.calls = append(k.recorder.calls, "OnCloseGroup")

	return nil
}

type mkeeper struct{ *recorder }

func (k mkeeper) GetOrder(sdk.Context, mv1.OrderID) (mtypes.Order, bool) {
	k.recorder.calls = append(k.recorder.calls, "GetOrder")

	return mtypes.Order{}, false
}

func (k mkeeper) GetBid(sdk.Context, mv1.BidID) (mtypes.Bid, bool) {
	k.recorder.calls = append(k.recorder.calls, "GetBid")

	return mtypes.Bid{}, false
}

func (k mkeeper) GetLease(sdk.Context, mv1.LeaseID) (mv1.Lease, bool) {
	k.recorder.calls = append(k.recorder.calls, "GetLease")

	return mv1.Lease{}, false
}

func (k mkeeper) OnGroupClosed(sdk.Context, dv1.GroupID, dtypes.Group_State) error { return nil }
func (k mkeeper) OnOrderClosed(sdk.Context, mtypes.Order) error                    { return nil }
func (k mkeeper) OnBidClosed(sdk.Context, mtypes.Bid) error                        { return nil }
func (k mkeeper) OnLeaseClosed(sdk.Context, mv1.Lease, mv1.Lease_State, mv1.LeaseClosedReason) error {
	return nil
}

func closedAccount(id escrowid.Account, state etypes.State) etypes.Account {
	return etypes.Account{ID: id, State: etypes.AccountState{State: state}}
}

// The escrow keeper calls OnEscrowAccountClosed for every closed or overdrawn account. A bid of a
// provider has an account of its own, and the hook has no deployment to close for it.
func TestOnEscrowAccountClosed_IgnoresAccountOfBid(t *testing.T) {
	bid := testutil.BidID(t)

	for name, state := range map[string]etypes.State{
		"closed":    etypes.StateClosed,
		"overdrawn": etypes.StateOverdrawn,
	} {
		t.Run(name, func(t *testing.T) {
			rec := &recorder{}
			h := hooks.New(dkeeper{recorder: rec}, mkeeper{recorder: rec})

			require.NoError(t, h.OnEscrowAccountClosed(sdk.Context{}, closedAccount(bid.ToEscrowAccountID(), state)))
			require.Empty(t, rec.calls, "the account of a bid reaches no keeper")
		})
	}
}

func TestOnEscrowAccountClosed_ClosesDeploymentOfDeploymentAccount(t *testing.T) {
	deployment := testutil.Deployment(t)
	deployment.State = dv1.DeploymentActive

	rec := &recorder{}
	h := hooks.New(dkeeper{recorder: rec, deployment: deployment}, mkeeper{recorder: rec})

	require.NoError(t, h.OnEscrowAccountClosed(sdk.Context{}, closedAccount(deployment.ID.ToEscrowAccountID(), etypes.StateClosed)))
	require.Contains(t, rec.calls, "CloseDeployment")
}

// An account of the deployment scope whose XID is no deployment id is an error of the chain, not an
// account of another scope: the hook returns it and reaches no keeper.
func TestOnEscrowAccountClosed_FailsOnDeploymentAccountWithBadXID(t *testing.T) {
	id := testutil.Deployment(t).ID.ToEscrowAccountID()
	id.XID = "not-a-deployment-id"

	rec := &recorder{}
	h := hooks.New(dkeeper{recorder: rec}, mkeeper{recorder: rec})

	require.Error(t, h.OnEscrowAccountClosed(sdk.Context{}, closedAccount(id, etypes.StateClosed)))
	require.Empty(t, rec.calls)
}

// A payment of a lease is the only payment scope; an id of another shape is ignored, not failed.
func TestOnEscrowPaymentClosed_IgnoresUnknownPaymentID(t *testing.T) {
	rec := &recorder{}
	h := hooks.New(dkeeper{recorder: rec}, mkeeper{recorder: rec})

	require.NoError(t, h.OnEscrowPaymentClosed(sdk.Context{}, etypes.Payment{
		ID: escrowid.Payment{AID: escrowid.Account{Scope: escrowid.ScopeBid, XID: "not/a/lease"}, XID: "x"},
	}))
	require.Empty(t, rec.calls)
}
