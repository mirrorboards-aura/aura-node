package xs3replicas

import (
	"math/rand"

	sdk "github.com/cosmos/cosmos-sdk/types"

	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

// removeReplica takes an active replica out of its bucket, as its provider or the manager (XS-7).
func removeReplica(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	type candidate struct {
		t       target
		replica xs3v1.Replica
		signer  string
	}

	var candidates []candidate

	for _, t := range w.targets {
		for _, replica := range t.active() {
			candidates = append(candidates, candidate{t, replica, replica.Lease.Provider})

			if t.manager != nil {
				candidates = append(candidates, candidate{t, replica, t.manager.Address.String()})
			}
		}
	}

	c, ok := pick(r, candidates)
	if !ok {
		return nil, "no active replica", nil
	}

	msg := &xs3v1.MsgRemoveReplica{Signer: c.signer, BucketId: c.t.bucket.Id, Lease: c.replica.Lease}

	return msg, "", w.deliver(ctx, msg)
}

// setReplicaMode sets SYNC on an active replica that is not SYNC (XS-75). Stage 1a has only SYNC
// (ValidateReplicaMode), so no message makes a replica ASYNC and this operation is a no-op until it does.
func setReplicaMode(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	type candidate struct {
		t       target
		replica xs3v1.Replica
	}

	var candidates []candidate

	for _, t := range w.targets {
		if t.manager == nil {
			continue
		}

		for _, replica := range t.active() {
			if replica.Mode != xs3v1.ReplicaMode_REPLICA_MODE_SYNC {
				candidates = append(candidates, candidate{t, replica})
			}
		}
	}

	c, ok := pick(r, candidates)
	if !ok {
		return nil, "no replica that is not SYNC: stage 1a has only the mode SYNC", nil
	}

	msg := &xs3v1.MsgSetReplicaMode{Signer: c.t.manager.Address.String(), BucketId: c.t.bucket.Id, Lease: c.replica.Lease, Mode: xs3v1.ReplicaMode_REPLICA_MODE_SYNC}

	return msg, "", w.deliver(ctx, msg)
}

// updateReplicated sets min_copies and the primary of a managed bucket that has replicas, keeping its
// other settings: min_copies changes only when the bucket stays out of the read-only state (XS-75), and
// the primary is empty or an active replica SYNC.
func updateReplicated(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	var candidates []target

	for _, t := range w.targets {
		if t.manager != nil && len(t.replicas) > 0 {
			candidates = append(candidates, t)
		}
	}

	t, ok := pick(r, candidates)
	if !ok {
		return nil, "no managed bucket with replicas", nil
	}

	b := t.bucket
	minCopies := 1 + uint32(r.Intn(2)) //nolint:gosec

	if minCopies != b.MinCopies {
		after := make([]xs3v1.Replica, len(t.replicas))
		copy(after, t.replicas)

		if b.ReadOnlySince != nil || (b.Term > 0 && !othersLead(minCopies, after, xs3v1.LeaseID{})) {
			minCopies = b.MinCopies
		}
	}

	var primary xs3v1.LeaseID

	var syncs []xs3v1.Replica

	for _, replica := range t.active() {
		if replica.Mode == xs3v1.ReplicaMode_REPLICA_MODE_SYNC {
			syncs = append(syncs, replica)
		}
	}

	if replica, ok := pick(r, syncs); ok && r.Intn(3) != 0 {
		primary = replica.Lease
	}

	msg := &xs3v1.MsgUpdateBucket{
		Signer:               t.manager.Address.String(),
		BucketId:             b.Id,
		Retention:            b.Retention,
		MinCopies:            minCopies,
		AppendOnlyPrefixes:   b.AppendOnlyPrefixes,
		Expiry:               b.Expiry,
		NotificationPrefixes: b.NotificationPrefixes,
		Primary:              primary,
	}

	return msg, "", w.deliver(ctx, msg)
}
