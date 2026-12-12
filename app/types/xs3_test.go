package types

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	ev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
)

// TestXs3PaymentHookSkipsWhatIsNoLease covers the part of the adapter of the hook that does not reach the
// module (spec: "Interfejs dla innych modułów"): a payment that is no payment of a lease, or whose lease
// has no valid shape, is skipped and the hook returns nil, since an error would abort the transaction of
// the market. The keeper is nil, so any call into the module would panic.
func TestXs3PaymentHookSkipsWhatIsNoLease(t *testing.T) {
	hook := xs3PaymentHook(nil)

	for name, id := range map[string]ev1.Payment{
		"another scope":           {AID: ev1.Account{Scope: ev1.ScopeBid, XID: "a/1/1/1/b"}, XID: "x"},
		"too few parts":           {AID: ev1.Account{Scope: ev1.ScopeDeployment, XID: "owner/1"}, XID: "1/1"},
		"not an address":          {AID: ev1.Account{Scope: ev1.ScopeDeployment, XID: "owner/1"}, XID: "1/1/provider"},
		"empty":                   {},
		"a seq that is no number": {AID: ev1.Account{Scope: ev1.ScopeDeployment, XID: "owner/x"}, XID: "1/1/provider"},
	} {
		require.NoError(t, hook(sdk.Context{}, etypes.Payment{ID: id}), name)
	}
}
