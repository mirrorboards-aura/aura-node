package xs3replicas

import (
	"errors"
	"fmt"
	"math/rand"

	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

// target is a bucket that the operations may work on, with what signs for it.
type target struct {
	bucket   xs3v1.Bucket
	replicas []xs3v1.Replica
	org      identityv1.Identity
	// host is the active key of the organization, which signs MsgHostingExec; nil when no simulation account is.
	host *simtypes.Account
	// manager is the active key of the identity of the bucket; nil when no simulation account is.
	manager *simtypes.Account
}

// world is the state an operation chooses from, read once.
type world struct {
	k       Keepers
	accs    []simtypes.Account
	byAddr  map[string]simtypes.Account
	targets []target
}

// readWorld reads the buckets that are no tombstone and not stale, with their replicas.
func readWorld(ctx sdk.Context, k Keepers, accs []simtypes.Account) (*world, error) {
	gs, err := k.Xs3.ExportGenesis(ctx)
	if err != nil {
		return nil, err
	}

	w := &world{k: k, accs: accs, byAddr: make(map[string]simtypes.Account, len(accs))}
	for _, acc := range accs {
		w.byAddr[acc.Address.String()] = acc
	}

	replicas := make(map[uint64][]xs3v1.Replica)
	for _, replica := range gs.Replicas {
		replicas[replica.BucketId] = append(replicas[replica.BucketId], replica)
	}

	for _, bucket := range gs.Buckets {
		if bucket.Destroyed {
			continue
		}

		epoch, err := k.Identities.ControlEpoch(ctx, bucket.IdentityId)
		if err != nil || epoch != bucket.ControlEpoch {
			continue // stale after a takeover (XS-57)
		}

		identity, err := k.Identities.Identity(ctx, bucket.IdentityId)
		if err != nil {
			return nil, err
		}

		org := identity
		if identity.OwnerId != 0 {
			if org, err = k.Identities.Identity(ctx, identity.OwnerId); err != nil {
				return nil, err
			}
		}

		t := target{bucket: bucket, replicas: replicas[bucket.Id], org: org}
		t.host = w.signerOf(ctx, org)
		t.manager = w.signerOf(ctx, identity)
		w.targets = append(w.targets, t)
	}

	return w, nil
}

// signerOf returns the simulation account that is the active key of identity, when the identity
// is enabled and the key is the one the chain resolves to it (ID-42).
func (w *world) signerOf(ctx sdk.Context, identity identityv1.Identity) *simtypes.Account {
	acc, ok := w.byAddr[identity.ActiveKey]
	if !ok {
		return nil
	}

	resolved, err := w.k.Identities.IdentityByActiveKey(ctx, acc.Address)
	if err != nil || resolved.Id != identity.Id {
		return nil
	}

	return &acc
}

// deliver sends msg to its handler in ctx.
func (w *world) deliver(ctx sdk.Context, msg sdk.Msg) error {
	handler := w.k.Router.Handler(msg)
	if handler == nil {
		return errors.New("no handler for " + sdk.MsgTypeURL(msg))
	}

	if _, err := handler(ctx, msg); err != nil {
		return fmt.Errorf("%s: %w", sdk.MsgTypeURL(msg), err)
	}

	return nil
}

// pick returns a random element of items.
func pick[T any](r *rand.Rand, items []T) (T, bool) {
	if len(items) == 0 {
		var zero T

		return zero, false
	}

	return items[r.Intn(len(items))], true
}

// active returns the replicas LEARNING and VOTING.
func (t target) active() []xs3v1.Replica {
	var out []xs3v1.Replica

	for _, replica := range t.replicas {
		if isActive(replica) {
			out = append(out, replica)
		}
	}

	return out
}

func isActive(replica xs3v1.Replica) bool {
	return replica.State == xs3v1.ReplicaState_REPLICA_STATE_LEARNING || replica.State == xs3v1.ReplicaState_REPLICA_STATE_VOTING
}

// leading reports whether a replica is a leading replica of a bucket with minCopies (XS-11).
func leading(minCopies uint32, replica xs3v1.Replica) bool {
	return replica.State == xs3v1.ReplicaState_REPLICA_STATE_VOTING &&
		(replica.Mode == xs3v1.ReplicaMode_REPLICA_MODE_SYNC || minCopies == 1)
}

// othersLead reports whether a replica other than except leads.
func othersLead(minCopies uint32, replicas []xs3v1.Replica, except xs3v1.LeaseID) bool {
	for _, replica := range replicas {
		if replica.Lease != except && leading(minCopies, replica) {
			return true
		}
	}

	return false
}
