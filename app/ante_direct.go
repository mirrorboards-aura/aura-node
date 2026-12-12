package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
)

// signedDirectly is the closed list of messages that the key must sign itself (ID-67), by type URL.
// The value is the condition under which a message of the type is on the list, nil when the type is
// on it always. MessageTreeDecorator looks messages up here, so a message is added in one place.
//
// The xs3 messages of the list (MsgRotateBucketKey with a non-empty owner_key, MsgAddWrappedKeys,
// xs3-spec XS-55) are on it with the condition RequiresDirectSignature of the message, the one
// source of that rule.
var signedDirectly = map[string]func(sdk.Msg) bool{
	sdk.MsgTypeURL(&identityv1.MsgSetEncryptionKey{}):      nil,
	sdk.MsgTypeURL(&identityv1.MsgRevokeDelegation{}):      revokesALongLivedDelegation,
	sdk.MsgTypeURL(&identityv1.MsgBulkRevokeDelegations{}): nil,
	sdk.MsgTypeURL(&budgetv1.MsgSetBudget{}):               nil,
	sdk.MsgTypeURL(&budgetv1.MsgUnfreezeBudget{}):          nil,
	sdk.MsgTypeURL(&budgetv1.MsgDeleteRootBudget{}):        nil,
	sdk.MsgTypeURL(&budgetv1.MsgAttach{}):                  nil,
	sdk.MsgTypeURL(&budgetv1.MsgDetach{}):                  nil,
	sdk.MsgTypeURL(&xs3v1.MsgRotateBucketKey{}):            requiresDirectSignature,
	sdk.MsgTypeURL(&xs3v1.MsgAddWrappedKeys{}):             requiresDirectSignature,
}

// requiresDirectSignature asks an xs3 message whether it is on the list of ID-67 and XS-55.
func requiresDirectSignature(msg sdk.Msg) bool {
	direct, ok := msg.(interface{ RequiresDirectSignature() bool })

	return ok && direct.RequiresDirectSignature()
}

// revokesALongLivedDelegation reports whether msg is a MsgRevokeDelegation of a SERVICE or CI
// delegation: it takes a permanent place on the revocation list, so the key signs it itself
// (ID-58, ID-59, ID-67).
func revokesALongLivedDelegation(msg sdk.Msg) bool {
	revoke, ok := msg.(*identityv1.MsgRevokeDelegation)

	return ok && (revoke.Kind == identityv1.DelegationKind_DELEGATION_KIND_SERVICE ||
		revoke.Kind == identityv1.DelegationKind_DELEGATION_KIND_CI)
}

// mustBeSignedDirectly reports whether msg is on the closed list of ID-67.
func mustBeSignedDirectly(msg sdk.Msg) bool {
	condition, listed := signedDirectly[sdk.MsgTypeURL(msg)]

	return listed && (condition == nil || condition(msg))
}
