package app_test

import (
	"context"
	"testing"
	"time"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/stretchr/testify/require"
	protov2 "google.golang.org/protobuf/proto"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	secretv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/secret/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

type directTx struct{ msgs []sdk.Msg }

func (tx directTx) GetMsgs() []sdk.Msg { return tx.msgs }

func (tx directTx) GetMsgsV2() ([]protov2.Message, error) { return nil, nil }

func directAddr(b byte) sdk.AccAddress {
	return sdk.AccAddress{b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b}
}

func directRegistry() codectypes.InterfaceRegistry {
	r := codectypes.NewInterfaceRegistry()
	authz.RegisterInterfaces(r)
	banktypes.RegisterInterfaces(r)
	govv1.RegisterInterfaces(r)
	identityv1.RegisterInterfaces(r)
	budgetv1.RegisterInterfaces(r)
	xs3v1.RegisterInterfaces(r)
	secretv1.RegisterInterfaces(r)

	return r
}

// directOnly are the messages of the closed list of ID-67 that the node knows today, each with the
// message that the key must sign itself. Of the xs3 messages, a rotation with an owner key and every
// addition of wrapped keys are on it (XS-55).
func directOnly() map[string]sdk.Msg {
	signer := directAddr(1).String()
	key := make([]byte, 33)

	return map[string]sdk.Msg{
		"MsgSetEncryptionKey":         &identityv1.MsgSetEncryptionKey{Signer: signer, Name: "acme-corp"},
		"MsgRevokeDelegation SERVICE": &identityv1.MsgRevokeDelegation{Signer: signer, Key: key, Kind: identityv1.DelegationKind_DELEGATION_KIND_SERVICE},
		"MsgRevokeDelegation CI":      &identityv1.MsgRevokeDelegation{Signer: signer, Key: key, Kind: identityv1.DelegationKind_DELEGATION_KIND_CI},
		"MsgBulkRevokeDelegations":    &identityv1.MsgBulkRevokeDelegations{Signer: signer},
		"MsgSetBudget":                &budgetv1.MsgSetBudget{Signer: signer},
		"MsgUnfreezeBudget":           &budgetv1.MsgUnfreezeBudget{Signer: signer},
		"MsgDeleteRootBudget":         &budgetv1.MsgDeleteRootBudget{Signer: signer},
		"MsgAttach":                   &budgetv1.MsgAttach{Signer: signer},
		"MsgDetach":                   &budgetv1.MsgDetach{Signer: signer},
		"MsgRotateBucketKey owner":    &xs3v1.MsgRotateBucketKey{Signer: signer, BucketId: 1, OwnerKey: &xs3v1.OwnerEpochKey{}},
		"MsgAddWrappedKeys":           &xs3v1.MsgAddWrappedKeys{Signer: signer, BucketId: 1},
	}
}

// viaAuthz are messages near the list that the grantee may send: the narrowing messages of the
// budget, the revocations of the short-lived kinds, and the others of identity.
func viaAuthz() map[string]sdk.Msg {
	signer := directAddr(1).String()
	key := make([]byte, 33)

	return map[string]sdk.Msg{
		"MsgRevokeDelegation CLIENT":          &identityv1.MsgRevokeDelegation{Signer: signer, Key: key, Kind: identityv1.DelegationKind_DELEGATION_KIND_CLIENT},
		"MsgRevokeDelegation JOB":             &identityv1.MsgRevokeDelegation{Signer: signer, Key: key, Kind: identityv1.DelegationKind_DELEGATION_KIND_JOB},
		"MsgRevokeDelegation BROWSER_SESSION": &identityv1.MsgRevokeDelegation{Signer: signer, Key: key, Kind: identityv1.DelegationKind_DELEGATION_KIND_BROWSER_SESSION},
		"MsgDeleteBudget":                     &budgetv1.MsgDeleteBudget{Signer: signer},
		"MsgCreateBudget":                     &budgetv1.MsgCreateBudget{Signer: signer},
		"MsgNarrowAttachment":                 &budgetv1.MsgNarrowAttachment{Signer: signer},
		"MsgStopSubject":                      &budgetv1.MsgStopSubject{Signer: signer},
		"MsgCreateOwnedIdentity":              &identityv1.MsgCreateOwnedIdentity{Signer: signer},
		"MsgRotateBucketKey platform":         &xs3v1.MsgRotateBucketKey{Signer: signer, BucketId: 1},
		"MsgCreateBucket":                     &xs3v1.MsgCreateBucket{Signer: signer, IdentityId: 1},
		"MsgDeleteBucket":                     &xs3v1.MsgDeleteBucket{Signer: signer, BucketId: 1},
		"MsgSend":                             banktypes.NewMsgSend(directAddr(1), directAddr(2), sdk.NewCoins(sdk.NewInt64Coin("uakt", 1))),
	}
}

func execOf(msgs ...sdk.Msg) *authz.MsgExec {
	e := authz.NewMsgExec(directAddr(2), msgs)

	return &e
}

func proposalOf(t *testing.T, msgs ...sdk.Msg) *govv1.MsgSubmitProposal {
	t.Helper()

	p, err := govv1.NewMsgSubmitProposal(msgs, sdk.NewCoins(), directAddr(3).String(), "", "title", "summary", false)
	require.NoError(t, err)

	return p
}

func hostingOf(t *testing.T, msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	t.Helper()

	anys := make([]*codectypes.Any, len(msgs))
	for i, m := range msgs {
		packed, err := codectypes.NewAnyWithValue(m)
		require.NoError(t, err)

		anys[i] = packed
	}

	return &identityv1.MsgHostingExec{Signer: directAddr(2).String(), IdentityId: 1, Msgs: anys}
}

// noGrants is the authz keeper of a chain with no grants: the tests of ID-67 look at the list only.
type noGrants struct{}

func (noGrants) GetAuthorization(context.Context, sdk.AccAddress, sdk.AccAddress, string) (authz.Authorization, *time.Time) {
	return nil, nil
}

func runDirect(t *testing.T, msgs ...sdk.Msg) (bool, error) {
	t.Helper()

	called := false
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) {
		called = true
		return ctx, nil
	}

	_, err := aura.NewMessageTreeDecorator(directRegistry(), aura.BudgetSpending{Authz: noGrants{}}).AnteHandle(sdk.Context{}, directTx{msgs: msgs}, false, next)

	return called, err
}

// ID-67: a message of the list passes when its key signs it in the transaction, and is rejected
// inside MsgExec, MsgSubmitProposal and MsgHostingExec, at depth 1, 2 and 3.
func TestDirectSigner_ListedMessagesNeedTheirKey(t *testing.T) {
	for name, msg := range directOnly() {
		called, err := runDirect(t, msg)
		require.NoError(t, err, name)
		require.True(t, called, name)

		wraps := map[string]func(...sdk.Msg) sdk.Msg{
			"exec":     func(m ...sdk.Msg) sdk.Msg { return execOf(m...) },
			"proposal": func(m ...sdk.Msg) sdk.Msg { return proposalOf(t, m...) },
			"hosting":  func(m ...sdk.Msg) sdk.Msg { return hostingOf(t, m...) },
		}

		for container, wrap := range wraps {
			depth1 := wrap(msg)
			depth2 := wrap(wrap(msg))
			depth3 := wrap(wrap(wrap(msg)))

			for depth, tx := range map[int]sdk.Msg{1: depth1, 2: depth2, 3: depth3} {
				called, err := runDirect(t, tx)
				require.ErrorIs(t, err, identityv1.ErrNotAllowed, "%s in %s at depth %d", name, container, depth)
				require.False(t, called, "%s in %s at depth %d", name, container, depth)
			}
		}

		// A mixed transaction: the listed message sits in a container beside others, and in the
		// second message of the transaction.
		called, err = runDirect(t, msg, execOf(banktypes.NewMsgSend(directAddr(1), directAddr(2), sdk.NewCoins(sdk.NewInt64Coin("uakt", 1))), msg))
		require.ErrorIs(t, err, identityv1.ErrNotAllowed, name)
		require.False(t, called, name)
	}
}

// ID-67: the messages that narrow a permission, the short-lived revocations and the rest of the
// messages go through authz, a proposal and a hosting account.
func TestDirectSigner_OtherMessagesPassAtEveryDepth(t *testing.T) {
	for name, msg := range viaAuthz() {
		for _, tx := range []sdk.Msg{
			msg,
			execOf(msg),
			execOf(execOf(msg)),
			execOf(execOf(execOf(msg))),
			proposalOf(t, execOf(msg)),
			hostingOf(t, msg),
			execOf(hostingOf(t, msg)),
		} {
			called, err := runDirect(t, tx)
			require.NoError(t, err, name)
			require.True(t, called, name)
		}
	}
}

// A container that cannot be read fails the transaction.
func TestDirectSigner_RejectsAnUnreadableContainer(t *testing.T) {
	bad := &identityv1.MsgHostingExec{Signer: directAddr(2).String(), IdentityId: 1, Msgs: []*codectypes.Any{{TypeUrl: "/aura.nope.v1.MsgNope", Value: []byte{1}}}}

	called, err := runDirect(t, bad)
	require.Error(t, err)
	require.False(t, called)
}
