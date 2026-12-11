// Package msgwalk walks the messages of a transaction into the messages they carry for later
// execution. The ante decorators that look at inner messages (FreezeDecorator of x/hold, the
// decorator of ID-67) share it, so that they all see the same messages at the same depth.
package msgwalk

import (
	errorsmod "cosmossdk.io/errors"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
)

// Walk calls fn on each message of msgs, at depth 0, and, depth first, on the messages each one
// carries for later execution, at the depth of its container plus one: those of an authz MsgExec,
// a gov MsgSubmitProposal and a MsgHostingExec (ID-74). It stops at the first error of fn, and
// fails when a container's messages cannot be read. registry decodes the inner messages of
// MsgHostingExec, which keeps its Any as it arrived. The messages of a MsgExec or a proposal inside
// MsgHostingExec are never unpacked, and the containers are not on the closed list of the hosting
// account, so the walk fails with ErrInvalidHostingMsg at them (ID-74).
func Walk(registry codectypes.InterfaceRegistry, msgs []sdk.Msg, fn func(msg sdk.Msg, depth int) error) error {
	return walk(registry, msgs, 0, false, fn)
}

func walk(registry codectypes.InterfaceRegistry, msgs []sdk.Msg, depth int, inHosting bool, fn func(sdk.Msg, int) error) error {
	for _, msg := range msgs {
		if err := fn(msg, depth); err != nil {
			return err
		}

		inner, err := Inner(registry, msg)
		if err != nil {
			if inHosting {
				return errorsmod.Wrapf(identityv1.ErrInvalidHostingMsg, "%s is not on the list of the hosting account: %s", sdk.MsgTypeURL(msg), err)
			}

			return err
		}

		_, hosting := msg.(*identityv1.MsgHostingExec)

		if err := walk(registry, inner, depth+1, hosting, fn); err != nil {
			return err
		}
	}

	return nil
}

// Inner returns the messages that msg carries for later execution, none for a message that is not
// a container.
func Inner(registry codectypes.InterfaceRegistry, msg sdk.Msg) ([]sdk.Msg, error) {
	switch m := msg.(type) {
	case *authz.MsgExec:
		return m.GetMessages()
	case *govv1.MsgSubmitProposal:
		return m.GetMsgs()
	case *identityv1.MsgHostingExec:
		return m.InnerMsgs(registry)
	default:
		return nil, nil
	}
}
