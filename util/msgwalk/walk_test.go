package msgwalk_test

import (
	"errors"
	"testing"

	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-node/util/msgwalk"
)

func registry() codectypes.InterfaceRegistry {
	r := codectypes.NewInterfaceRegistry()
	authz.RegisterInterfaces(r)
	banktypes.RegisterInterfaces(r)
	govv1.RegisterInterfaces(r)
	identityv1.RegisterInterfaces(r)

	return r
}

func addr(b byte) sdk.AccAddress {
	return sdk.AccAddress{b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b, b}
}

func send(from sdk.AccAddress) *banktypes.MsgSend {
	return banktypes.NewMsgSend(from, addr(9), sdk.NewCoins(sdk.NewInt64Coin("uakt", 1)))
}

func exec(msgs ...sdk.Msg) *authz.MsgExec {
	e := authz.NewMsgExec(addr(2), msgs)

	return &e
}

func hostingExec(t *testing.T, msgs ...sdk.Msg) *identityv1.MsgHostingExec {
	t.Helper()

	anys := make([]*codectypes.Any, len(msgs))
	for i, m := range msgs {
		packed, err := codectypes.NewAnyWithValue(m)
		require.NoError(t, err)

		anys[i] = packed
	}

	return &identityv1.MsgHostingExec{Signer: addr(2).String(), IdentityId: 1, Msgs: anys}
}

type visit struct {
	url   string
	depth int
}

func visits(t *testing.T, msgs ...sdk.Msg) []visit {
	t.Helper()

	var out []visit

	err := msgwalk.Walk(registry(), msgs, func(msg sdk.Msg, depth int) error {
		out = append(out, visit{sdk.MsgTypeURL(msg), depth})
		return nil
	})
	require.NoError(t, err)

	return out
}

const (
	execURL     = "/cosmos.authz.v1beta1.MsgExec"
	sendURL     = "/cosmos.bank.v1beta1.MsgSend"
	proposalURL = "/cosmos.gov.v1.MsgSubmitProposal"
	hostingURL  = "/aura.identity.v1.MsgHostingExec"
)

// Walk calls fn on each message and, depth first, on the messages it carries for later
// execution: those of MsgExec, MsgSubmitProposal and MsgHostingExec, with the depth of each.
func TestWalk_VisitsEveryDepthFirst(t *testing.T) {
	proposal, err := govv1.NewMsgSubmitProposal([]sdk.Msg{exec(send(addr(1)))}, sdk.NewCoins(), addr(3).String(), "", "t", "s", false)
	require.NoError(t, err)

	got := visits(t, send(addr(1)), exec(exec(send(addr(1)))), proposal, hostingExec(t, send(addr(1)), send(addr(1))))
	require.Equal(t, []visit{
		{sendURL, 0},
		{execURL, 0}, {execURL, 1}, {sendURL, 2},
		{proposalURL, 0}, {execURL, 1}, {sendURL, 2},
		{hostingURL, 0}, {sendURL, 1}, {sendURL, 1},
	}, got)
}

func TestWalk_GoesThreeLevelsDeepThroughEveryContainer(t *testing.T) {
	proposal, err := govv1.NewMsgSubmitProposal([]sdk.Msg{exec(send(addr(1)))}, sdk.NewCoins(), addr(3).String(), "", "t", "s", false)
	require.NoError(t, err)

	got := visits(t, exec(hostingExec(t, send(addr(1)))), exec(proposal))
	require.Equal(t, []visit{
		{execURL, 0}, {hostingURL, 1}, {sendURL, 2},
		{execURL, 0}, {proposalURL, 1}, {execURL, 2}, {sendURL, 3},
	}, got)
}

// An inner message that cannot be read fails the walk with the error of the container, and so does
// an error of fn, which stops it.
func TestWalk_Errors(t *testing.T) {
	unknown := &identityv1.MsgHostingExec{Signer: addr(2).String(), IdentityId: 1, Msgs: []*codectypes.Any{{TypeUrl: "/aura.nope.v1.MsgNope", Value: []byte{1}}}}

	err := msgwalk.Walk(registry(), []sdk.Msg{unknown}, func(sdk.Msg, int) error { return nil })
	require.ErrorIs(t, err, identityv1.ErrInvalidHostingMsg)

	count := 0
	boom := errors.New("boom")

	err = msgwalk.Walk(registry(), []sdk.Msg{send(addr(1)), send(addr(1))}, func(sdk.Msg, int) error {
		count++
		return boom
	})
	require.ErrorIs(t, err, boom)
	require.Equal(t, 1, count)
}

// The messages of a MsgExec or of a proposal inside MsgHostingExec are never unpacked, and neither
// container is on the closed list of the hosting account, so the walk fails with ErrInvalidHostingMsg
// (ID-74) instead of the error of the SDK about messages that were not unpacked.
func TestWalk_AContainerInsideHostingExecIsAnInvalidHostingMessage(t *testing.T) {
	proposal, err := govv1.NewMsgSubmitProposal([]sdk.Msg{send(addr(1))}, sdk.NewCoins(), addr(3).String(), "", "t", "s", false)
	require.NoError(t, err)

	for name, container := range map[string]sdk.Msg{
		"authz":    exec(send(addr(1))),
		"proposal": proposal,
	} {
		err := msgwalk.Walk(registry(), []sdk.Msg{hostingExec(t, container)}, func(sdk.Msg, int) error { return nil })
		require.ErrorIs(t, err, identityv1.ErrInvalidHostingMsg, name)
	}
}
