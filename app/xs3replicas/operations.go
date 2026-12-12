package xs3replicas

import (
	"math/rand"

	"github.com/cosmos/cosmos-sdk/baseapp"
	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"
	"github.com/cosmos/cosmos-sdk/x/simulation"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

// Operation weights of the messages of the replicas.
const (
	OpWeightMsgDeclareReplica    = "op_weight_msg_declare_replica"     //nolint:gosec
	OpWeightMsgConfirmReplica    = "op_weight_msg_confirm_replica"     //nolint:gosec
	OpWeightMsgSuspendReplica    = "op_weight_msg_suspend_replica"     //nolint:gosec
	OpWeightMsgRemoveReplica     = "op_weight_msg_remove_replica"      //nolint:gosec
	OpWeightMsgSetReplicaMode    = "op_weight_msg_set_replica_mode"    //nolint:gosec
	OpWeightMsgUpdateReplicated  = "op_weight_msg_update_replicated"   //nolint:gosec
	OpWeightMsgCloseReplicaLease = "op_weight_msg_close_replica_lease" //nolint:gosec

	DefaultWeightMsgDeclareReplica    = 400
	DefaultWeightMsgConfirmReplica    = 500
	DefaultWeightMsgSuspendReplica    = 150
	DefaultWeightMsgRemoveReplica     = 100
	DefaultWeightMsgSetReplicaMode    = 20
	DefaultWeightMsgUpdateReplicated  = 100
	DefaultWeightMsgCloseReplicaLease = 60
)

// operation does its work in a cache of the block: it delivers the messages it needs and returns the
// message the operation is about. A non-empty reason says that no message fits the state, which makes
// a no-op; an error is a message that the chain refused, which fails the simulation.
type operation func(r *rand.Rand, ctx sdk.Context, w *world) (msg sdk.Msg, reason string, err error)

func operations(appParams simtypes.AppParams, k Keepers) simulation.WeightedOperations {
	weight := func(key string, def int) int {
		var v int
		appParams.GetOrGenerate(key, &v, nil, func(_ *rand.Rand) { v = def })

		return v
	}

	return simulation.WeightedOperations{
		simulation.NewWeightedOperation(weight(OpWeightMsgDeclareReplica, DefaultWeightMsgDeclareReplica), newOperation(k, &xs3v1.MsgDeclareReplica{}, declareReplica)),
		simulation.NewWeightedOperation(weight(OpWeightMsgConfirmReplica, DefaultWeightMsgConfirmReplica), newOperation(k, &xs3v1.MsgConfirmReplica{}, confirmReplica)),
		simulation.NewWeightedOperation(weight(OpWeightMsgSuspendReplica, DefaultWeightMsgSuspendReplica), newOperation(k, &xs3v1.MsgSuspendReplica{}, suspendReplica)),
		simulation.NewWeightedOperation(weight(OpWeightMsgRemoveReplica, DefaultWeightMsgRemoveReplica), newOperation(k, &xs3v1.MsgRemoveReplica{}, removeReplica)),
		simulation.NewWeightedOperation(weight(OpWeightMsgSetReplicaMode, DefaultWeightMsgSetReplicaMode), newOperation(k, &xs3v1.MsgSetReplicaMode{}, setReplicaMode)),
		simulation.NewWeightedOperation(weight(OpWeightMsgUpdateReplicated, DefaultWeightMsgUpdateReplicated), newOperation(k, &xs3v1.MsgUpdateBucket{}, updateReplicated)),
		simulation.NewWeightedOperation(weight(OpWeightMsgCloseReplicaLease, DefaultWeightMsgCloseReplicaLease), newOperation(k, &mvbeta.MsgCloseLease{}, closeReplicaLease)),
	}
}

func newOperation(k Keepers, msgType sdk.Msg, run operation) simtypes.Operation {
	return func(r *rand.Rand, _ *baseapp.BaseApp, ctx sdk.Context, accs []simtypes.Account, _ string) (simtypes.OperationMsg, []simtypes.FutureOperation, error) {
		route := xs3v1.ModuleName
		w, err := readWorld(ctx, k, accs)
		if err != nil {
			return simtypes.NoOpMsg(route, sdk.MsgTypeURL(msgType), "unable to read state"), nil, err
		}

		cacheCtx, write := ctx.CacheContext()

		msg, reason, err := run(r, cacheCtx, w)
		if err != nil {
			return simtypes.NoOpMsg(route, sdk.MsgTypeURL(msgType), "the handler rejected the message"), nil, err
		}

		if reason != "" {
			return simtypes.NoOpMsg(route, sdk.MsgTypeURL(msgType), reason), nil, nil
		}

		write()
		ctx.EventManager().EmitEvents(cacheCtx.EventManager().Events())

		return simtypes.NewOperationMsgBasic(route, sdk.MsgTypeURL(msg), "", true, nil), nil, nil
	}
}

// closeReplicaLease closes a lease of a replica through x/market, as the owner: the escrow closes the
// payment and calls the hook of xs3 (spec: "Hak i EndBlocker").
func closeReplicaLease(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	type candidate struct {
		t       target
		replica xs3v1.Replica
	}

	var candidates []candidate

	for _, t := range w.targets {
		if t.host == nil {
			continue
		}

		for _, replica := range t.replicas {
			lease, found := w.k.Market.GetLease(ctx, v1LeaseID(replica.Lease))
			if found && lease.State == v1.LeaseActive {
				candidates = append(candidates, candidate{t, replica})
			}
		}
	}

	c, ok := pick(r, candidates)
	if !ok {
		return nil, "no open lease of a replica", nil
	}

	msg := &mvbeta.MsgCloseLease{ID: v1LeaseID(c.replica.Lease), Reason: v1.LeaseClosedReasonOwner}

	return msg, "", w.hostingExec(ctx, c.t, msg)
}

func v1LeaseID(id xs3v1.LeaseID) v1.LeaseID {
	return v1.LeaseID{Owner: id.Owner, DSeq: id.Dseq, GSeq: id.Gseq, OSeq: id.Oseq, Provider: id.Provider, BSeq: id.Bseq}
}

// suspendReplica suspends a replica VOTING, as the manager, or as its provider when another leading
// replica stays (XS-23).
func suspendReplica(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	type candidate struct {
		t       target
		replica xs3v1.Replica
		signer  string
	}

	var candidates []candidate

	for _, t := range w.targets {
		for _, replica := range t.replicas {
			if replica.State != xs3v1.ReplicaState_REPLICA_STATE_VOTING {
				continue
			}

			if t.manager != nil {
				candidates = append(candidates, candidate{t, replica, t.manager.Address.String()})
			}

			if !leading(t.bucket.MinCopies, replica) || othersLead(t.bucket.MinCopies, t.replicas, replica.Lease) {
				candidates = append(candidates, candidate{t, replica, replica.Lease.Provider})
			}
		}
	}

	c, ok := pick(r, candidates)
	if !ok {
		return nil, "no replica VOTING that may be suspended", nil
	}

	msg := &xs3v1.MsgSuspendReplica{Signer: c.signer, BucketId: c.t.bucket.Id, Lease: c.replica.Lease}

	return msg, "", w.deliver(ctx, msg)
}
