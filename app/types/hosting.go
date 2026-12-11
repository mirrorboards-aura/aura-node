package types

import (
	"context"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"

	bmekeeper "github.com/mirrorboards-aura/aura-node/x/bme/keeper"
	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
)

// HostingMsgTypeURLs returns the closed list of messages that the hosting account of an
// organization may send through MsgHostingExec (ID-74): the messages of a tenant of the deployment
// module, of leases, of the escrow deposit, of the swaps of bme and the transfer of x/bank. The
// messages of providers and of governance of these modules are not on it, and neither are those of
// x/cert, because the certificate of the account would outlive a sale of the organization. The xs3
// messages of the list (MsgCreateBucket, MsgDeclareReplica, ID-74) join it with the xs3 module in
// stage L4a.
func HostingMsgTypeURLs() []string {
	return []string{
		sdk.MsgTypeURL(&dvbeta.MsgCreateDeployment{}),
		sdk.MsgTypeURL(&dvbeta.MsgUpdateDeployment{}),
		sdk.MsgTypeURL(&dvbeta.MsgCloseDeployment{}),
		sdk.MsgTypeURL(&dvbeta.MsgCloseGroup{}),
		sdk.MsgTypeURL(&dvbeta.MsgPauseGroup{}),
		sdk.MsgTypeURL(&dvbeta.MsgStartGroup{}),
		sdk.MsgTypeURL(&mvbeta.MsgCreateLease{}),
		sdk.MsgTypeURL(&mvbeta.MsgCloseLease{}),
		sdk.MsgTypeURL(&escrowv1.MsgAccountDeposit{}),
		sdk.MsgTypeURL(&bmetypes.MsgBurnMint{}),
		sdk.MsgTypeURL(&bmetypes.MsgMintACT{}),
		sdk.MsgTypeURL(&bmetypes.MsgBurnACT{}),
		sdk.MsgTypeURL(&banktypes.MsgSend{}),
	}
}

// hostingDeployments is the adapter over the deployment keeper that answers for the hosting account
// of an organization: it is a holder of the identity (ID-35) and a transfer guard (ID-71) that
// reports an open deployment, the first entry of the open deployments of the account.
type hostingDeployments struct {
	deployments dkeeper.IKeeper
}

var (
	_ identitykeeper.Holder        = hostingDeployments{}
	_ identitykeeper.TransferGuard = hostingDeployments{}
)

// Holds reports whether the hosting account of identity id has an open deployment (ID-35).
func (h hostingDeployments) Holds(ctx context.Context, id uint64) (bool, error) {
	return h.deployments.HasActiveDeployment(sdk.UnwrapSDKContext(ctx), identityv1.HostingAccountAddress(id).String())
}

// BlocksTransfer reports the same for the IDENTITY mode of a takeover (ID-71).
func (h hostingDeployments) BlocksTransfer(ctx context.Context, id uint64) (bool, error) {
	return h.Holds(ctx, id)
}

// hostingSwaps is the adapter over the bme keeper that answers for the hosting account: it is a
// holder (ID-35) and a transfer guard (ID-71) that reports a swap in progress with the account as
// the source, the first entry of the pending requests of the account in each direction.
type hostingSwaps struct {
	bme bmekeeper.Keeper
}

var (
	_ identitykeeper.Holder        = hostingSwaps{}
	_ identitykeeper.TransferGuard = hostingSwaps{}
)

// Holds reports whether the hosting account of identity id has a swap in progress (ID-35).
func (h hostingSwaps) Holds(ctx context.Context, id uint64) (bool, error) {
	return h.bme.HasPendingFrom(sdk.UnwrapSDKContext(ctx), identityv1.HostingAccountAddress(id).String())
}

// BlocksTransfer reports the same for the IDENTITY mode of a takeover (ID-71).
func (h hostingSwaps) BlocksTransfer(ctx context.Context, id uint64) (bool, error) {
	return h.Holds(ctx, id)
}

// registerHostingAccount wires the hosting account of ID-73 into the identity keeper while the app
// is built: the closed list of messages and the message router of MsgHostingExec (ID-74), and the
// adapters of deployments and bme as holders (ID-35) and as the transfer guards of ID-71, beside
// the one the identity keeper has of its own for the balance of the account.
func (app *App) registerHostingAccount(cdc codec.Codec, router identitykeeper.HostingRouter) {
	identity := app.Keepers.Aura.Identity

	identity.SetHostingExec(cdc, router, HostingMsgTypeURLs())

	deployments := hostingDeployments{deployments: app.Keepers.Aura.Deployment}
	identity.AddHolder(deployments)
	identity.AddTransferGuard(deployments)

	swaps := hostingSwaps{bme: app.Keepers.Aura.Bme}
	identity.AddHolder(swaps)
	identity.AddTransferGuard(swaps)
}
