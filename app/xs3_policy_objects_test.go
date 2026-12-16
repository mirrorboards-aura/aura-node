package app_test

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	policyv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/policy/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

// bucketRule returns the content of a policy with one inbound rule that lets any peer read the buckets
// of refs and whose scope of objects names the buckets of ids.
func bucketRule(refs []string, ids ...uint64) policyv1.PolicyContent {
	targets := make([]policyv1.Target, 0, len(refs))
	for _, ref := range refs {
		targets = append(targets, policyv1.Target{Kind: policyv1.TargetKind_TARGET_KIND_BUCKET, BucketRef: ref})
	}

	objects := make([]xs3v1.ObjectScope, 0, len(ids))
	for _, id := range ids {
		objects = append(objects, xs3v1.ObjectScope{
			BucketId: id,
			Scope:    &xs3v1.ObjectScope_Read{Read: &xs3v1.ObjectVersion{Key: "in/", Version: 1}},
		})
	}

	return policyv1.PolicyContent{
		InboundDefault:  policyv1.Default_DEFAULT_ORGANIZATION,
		OutboundDefault: policyv1.Default_DEFAULT_ALLOW,
		WakeLimit:       policyv1.WakeLimit{Count: 5, PeriodSeconds: 60},
		Rules: []policyv1.Rule{{
			Direction: policyv1.Direction_DIRECTION_INBOUND,
			Effect:    policyv1.Effect_EFFECT_ALLOW,
			Actions:   []policyv1.Action{policyv1.Action_ACTION_READ},
			Peers:     []policyv1.Peer{{Kind: policyv1.PeerKind_PEER_KIND_ANY}},
			Targets:   targets,
			Objects:   objects,
		}},
	}
}

// TestPL24_SetPolicyObjectScopeThroughTheApp drives MsgSetPolicy through the real app, whose policy keeper
// resolves the buckets of the targets through the xs3 keeper: an entry that names the bucket of a target is
// stored, an entry that names another existing bucket is refused with ErrObjectScopeOutsideTargets, and a
// target that is a tombstone still owns its entries.
func TestPL24_SetPolicyObjectScopeThroughTheApp(t *testing.T) {
	c := newReplicaChain(t)

	bucketA, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx, c.bucket)
	require.NoError(t, err)

	xs3Params, err := c.app.Keepers.Aura.Xs3.Params(c.ctx)
	require.NoError(t, err)
	require.NoError(t, fund(c.ctx, c.app, c.hosting, sdk.NewCoins(xs3Params.BucketDeposit)))

	respB := c.send(&xs3v1.MsgCreateBucket{
		Signer: c.hosting.String(), IdentityId: c.identity, Name: "other", Custody: identityv1.Custody_CUSTODY_PLATFORM,
		XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{}, MinCopies: 1,
	})
	idB := respB.(*xs3v1.MsgCreateBucketResponse).BucketId
	require.NotEqual(t, c.bucket, idB)

	set := func(content policyv1.PolicyContent, version uint64) *policyv1.MsgSetPolicy {
		return &policyv1.MsgSetPolicy{Signer: c.owner.String(), Content: content, ExpectedVersion: version}
	}

	// The bucket of the target is accepted.
	version := c.send(set(bucketRule([]string{bucketA.Ref}, c.bucket), 0)).(*policyv1.MsgSetPolicyResponse).Version
	require.NotZero(t, version)

	// Another existing bucket that is no target is refused, and the policy stays.
	c.fails(set(bucketRule([]string{bucketA.Ref}, idB), version), policyv1.ErrObjectScopeOutsideTargets)
	c.fails(set(bucketRule([]string{bucketA.Ref}, c.bucket, idB), version), policyv1.ErrObjectScopeOutsideTargets)

	// After the deletion the bucket is a tombstone, which its target still names.
	c.send(&xs3v1.MsgDeleteBucket{Signer: c.owner.String(), BucketId: c.bucket})

	deleted, err := c.app.Keepers.Aura.Xs3.Bucket(c.ctx, c.bucket)
	require.NoError(t, err)
	require.True(t, deleted.Destroyed, "the bucket is a tombstone")

	version = c.send(set(bucketRule([]string{bucketA.Ref}, c.bucket), version)).(*policyv1.MsgSetPolicyResponse).Version
	c.fails(set(bucketRule([]string{bucketA.Ref}, idB), version), policyv1.ErrObjectScopeOutsideTargets)
}
