package types

import (
	"context"
	"fmt"
	"strings"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	escrowv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	identitykeeper "github.com/mirrorboards-aura/aura-node-modules/identity/keeper"

	bmekeeper "github.com/mirrorboards-aura/aura-node/x/bme/keeper"
	dkeeper "github.com/mirrorboards-aura/aura-node/x/deployment/keeper"
)

// HostingMsgTypeURLs returns the closed list of messages that the hosting account of an
// organization may send through MsgHostingExec (ID-74): the messages of a tenant of the deployment
// module, of leases, of the escrow deposit, of the swaps of bme and the transfer of x/bank. The
// messages of providers and of governance of these modules are not on it, and neither are those of
// x/cert, because the certificate of the account would outlive a sale of the organization. The messages
// of xs3 that the hosting account signs, MsgCreateBucket and MsgDeclareReplica, are on it (XS-59).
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
		sdk.MsgTypeURL(&xs3v1.MsgCreateBucket{}),
		sdk.MsgTypeURL(&xs3v1.MsgDeclareReplica{}),
	}
}

// CheckHostingMsg is the shape check of the inner messages of MsgHostingExec that the application
// gives the identity keeper (ID-74). It reads no state, because the hosting account is known from
// the identifier of the identity. The swaps of bme must pay the hosting account, since they take
// any destination, and MsgAccountDeposit must fund a deployment of the hosting account, since a
// deposit into the escrow of another owner pays the provider of that deployment; the escrow of a
// bid is not a deployment. Without these a grant without MsgSend (ID-80) would move funds out.
// The other types of the list name no address but the signer: the deployments, groups and leases
// carry the owner as their only signer, and MsgSend is what a grant allows or not. MsgCreateBucket
// and MsgDeclareReplica name no address but the signer either (the lease of a replica is checked by xs3), and the keeper of xs3 checks that the signer is the hosting
// account of the organization of the identity_id (XS-59), so a signer of another account fails here
// as the only signer that is not the hosting account.
func CheckHostingMsg(account sdk.AccAddress, msg sdk.Msg) error {
	switch m := msg.(type) {
	case *bmetypes.MsgBurnMint:
		return checkSwapDestination(account, m.To)
	case *bmetypes.MsgMintACT:
		return checkSwapDestination(account, m.To)
	case *bmetypes.MsgBurnACT:
		return checkSwapDestination(account, m.To)
	case *escrowv1.MsgAccountDeposit:
		return checkDepositTarget(account, m.ID)
	default:
		return nil
	}
}

func checkSwapDestination(account sdk.AccAddress, to string) error {
	dest, err := sdk.AccAddressFromBech32(to)
	if err != nil || !account.Equals(dest) {
		return fmt.Errorf("the destination of a swap is %q, not the hosting account %s", to, account)
	}

	return nil
}

func checkDepositTarget(account sdk.AccAddress, id escrowid.Account) error {
	owner, _, _ := strings.Cut(id.XID, "/")

	if id.Scope != escrowid.ScopeDeployment {
		return fmt.Errorf("a deposit goes to the escrow of a deployment, not of scope %s", id.Scope)
	}

	if owner != account.String() {
		return fmt.Errorf("the escrow %s is not of a deployment of the hosting account %s", id.Key(), account)
	}

	return nil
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

	identity.SetHostingExec(cdc, router, HostingMsgTypeURLs(), CheckHostingMsg)

	deployments := hostingDeployments{deployments: app.Keepers.Aura.Deployment}
	identity.AddHolder(deployments)
	identity.AddTransferGuard(deployments)

	swaps := hostingSwaps{bme: app.Keepers.Aura.Bme}
	identity.AddHolder(swaps)
	identity.AddTransferGuard(swaps)
}
