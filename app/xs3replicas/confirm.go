package xs3replicas

import (
	"errors"
	"math/rand"
	"time"

	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	simtypes "github.com/cosmos/cosmos-sdk/types/simulation"

	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

var errNoOrder = errors.New("the deployment of a replica made no order")

// signADR036 signs input with key in the form of XS-62.
func signADR036(key cryptotypes.PrivKey, input []byte) ([]byte, error) {
	return key.Sign(xs3v1.ADR036SignBytes(sdk.AccAddress(key.PubKey().Address()).String(), input))
}

// serverKey is the key of the XS3 server of a provider, derived from its address.
func serverKey(provider sdk.AccAddress) *secp256k1.PrivKey {
	return secp256k1.GenPrivKeyFromSecret(append([]byte("xs3-sim-server/"), provider...))
}

// delegation returns the delegation of the provider to its server, valid for a day around the block time.
func delegation(ctx sdk.Context, provider simtypes.Account) (xs3v1.ProviderDelegation, error) {
	content := xs3v1.ProviderDelegationContent{
		ChainId:   ctx.ChainID(),
		Provider:  provider.Address.String(),
		ServerKey: serverKey(provider.Address).PubKey().Bytes(),
		NotBefore: ctx.BlockTime().Add(-time.Hour),
		NotAfter:  ctx.BlockTime().Add(23 * time.Hour),
	}

	input, err := xs3v1.ProviderDelegationSigningInput(&content)
	if err != nil {
		return xs3v1.ProviderDelegation{}, err
	}

	signature, err := signADR036(provider.PrivKey, input)

	return xs3v1.ProviderDelegation{Content: content, ProviderPubKey: provider.PubKey.Bytes(), Signature: signature}, err
}

func randomBytes(r *rand.Rand, n int) []byte {
	b := make([]byte, n)
	_, _ = r.Read(b)

	return b
}

// confirmReplica confirms a replica LEARNING: at term 0 without a certificate, later with the certificate
// of the server of the leader, or, while the bucket is read-only, with that of the manager, with the
// signed states of R11 when min_copies is 2 (XS-11, XS-24, XS-62).
func confirmReplica(r *rand.Rand, ctx sdk.Context, w *world) (sdk.Msg, string, error) {
	type candidate struct {
		t       target
		replica xs3v1.Replica
	}

	var candidates []candidate

	for _, t := range w.targets {
		for _, replica := range t.replicas {
			if replica.State == xs3v1.ReplicaState_REPLICA_STATE_LEARNING {
				candidates = append(candidates, candidate{t, replica})
			}
		}
	}

	c, ok := pick(r, candidates)
	if !ok {
		return nil, "no replica LEARNING", nil
	}

	b := c.t.bucket
	msg := &xs3v1.MsgConfirmReplica{Signer: c.replica.Lease.Provider, BucketId: b.Id, Lease: c.replica.Lease}

	if b.Term == 0 {
		return msg, "", w.deliver(ctx, msg)
	}

	cert := xs3v1.ReplicaCertificate{
		ChainId:         ctx.ChainID(),
		BucketId:        b.Id,
		Lease:           c.replica.Lease,
		Term:            b.Term,
		LogIndex:        1 + uint64(r.Intn(1000)), //nolint:gosec
		MerkleRoot:      randomBytes(r, xs3v1.MerkleRootLength),
		ExpiresAtHeight: ctx.BlockHeight() + int64(r.Intn(int(xs3v1.MaxCertificateBlocks)+1)),
		Incarnation:     randomBytes(r, xs3v1.IncarnationLength),
	}

	input, err := xs3v1.ReplicaCertificateSigningInput(&cert)
	if err != nil {
		return nil, "", err
	}

	msg.Certificate = cert

	if b.ReadOnlySince == nil {
		reason, err := signByLeader(ctx, w, c.t, input, msg)
		if reason != "" || err != nil {
			return nil, reason, err
		}

		return msg, "", w.deliver(ctx, msg)
	}

	if c.t.manager == nil {
		return nil, "the bucket is read-only and no simulation account is its manager", nil
	}

	if msg.Signature, err = signADR036(c.t.manager.PrivKey, input); err != nil {
		return nil, "", err
	}

	msg.SignedBy = &xs3v1.MsgConfirmReplica_ManagerPubKey{ManagerPubKey: c.t.manager.PubKey.Bytes()}

	if b.MinCopies == 2 {
		if reason, err := restoreStatuses(r, ctx, w, c.t, msg); reason != "" || err != nil {
			return nil, reason, err
		}
	}

	return msg, "", w.deliver(ctx, msg)
}

// signByLeader signs the certificate with the server of the leader.
func signByLeader(ctx sdk.Context, w *world, t target, input []byte, msg *xs3v1.MsgConfirmReplica) (string, error) {
	var leader *xs3v1.Replica

	for i := range t.replicas {
		if t.replicas[i].Lease == t.bucket.Leader {
			leader = &t.replicas[i]
		}
	}

	if leader == nil || !leading(t.bucket.MinCopies, *leader) {
		return "the leader is not a leading replica", nil
	}

	provider, ok := w.byAddr[leader.Lease.Provider]
	if !ok {
		return "the provider of the leader is no simulation account", nil
	}

	d, err := delegation(ctx, provider)
	if err != nil {
		return "", err
	}

	if msg.Signature, err = signADR036(serverKey(provider.Address), input); err != nil {
		return "", err
	}

	msg.SignedBy = &xs3v1.MsgConfirmReplica_Server{Server: &d}

	return "", nil
}

// restoreStatuses adds the signed states of the restore of R11: one of every replica to read, read after
// the window of freshness and not after the block, all of the incarnation, the index and the root of the
// certificate for the confirmed one and of no higher triple for the others; in one case in three one
// other replica has no state, and in one in four one has backend_lost, so at most one is missing.
func restoreStatuses(r *rand.Rand, ctx sdk.Context, w *world, t target, msg *xs3v1.MsgConfirmReplica) (string, error) {
	fresh := t.bucket.ReadOnlySince.Add(xs3v1.RestoreFreshnessWindow)
	if ctx.BlockTime().Before(fresh) {
		return "the window of freshness of the restore is not over", nil
	}

	var others []int

	for i, replica := range t.replicas {
		if replica.Lease != msg.Lease {
			others = append(others, i)
		}
	}

	skip, lost := -1, -1

	if len(others) > 0 {
		switch r.Intn(12) {
		case 0, 1, 2, 3:
			skip = others[r.Intn(len(others))]
		case 4, 5, 6:
			lost = others[r.Intn(len(others))]
		}
	}

	for i, replica := range t.replicas {
		if i == skip {
			continue
		}

		provider, ok := w.byAddr[replica.Lease.Provider]
		if !ok {
			return "a provider to read is no simulation account", nil
		}

		status := xs3v1.ReplicaStatus{
			ChainId:        ctx.ChainID(),
			BucketId:       t.bucket.Id,
			Lease:          replica.Lease,
			Incarnation:    msg.Certificate.Incarnation,
			LogIndex:       msg.Certificate.LogIndex,
			MerkleRoot:     msg.Certificate.MerkleRoot,
			LastEntryTerm:  1,
			LastEntryStart: 1,
			BackendLost:    i == lost,
			ChainTime:      fresh.Add(time.Duration(r.Int63n(int64(ctx.BlockTime().Sub(fresh)) + 1))),
		}

		if replica.Lease != msg.Lease {
			status.LogIndex = uint64(r.Int63n(int64(msg.Certificate.LogIndex) + 1)) //nolint:gosec
			status.MerkleRoot = randomBytes(r, xs3v1.MerkleRootLength)
		}

		input, err := xs3v1.ReplicaStatusSigningInput(&status)
		if err != nil {
			return "", err
		}

		signature, err := signADR036(serverKey(provider.Address), input)
		if err != nil {
			return "", err
		}

		d, err := delegation(ctx, provider)
		if err != nil {
			return "", err
		}

		msg.Statuses = append(msg.Statuses, xs3v1.SignedReplicaStatus{Status: status, Signature: signature, Delegation: d})
	}

	return "", nil
}
