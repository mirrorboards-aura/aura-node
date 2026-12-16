package imports

import (
	"context"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authzkeeper "github.com/cosmos/cosmos-sdk/x/authz/keeper"
	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	dvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1beta4"
	escrowid "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/id/v1"
	etypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/escrow/types/v1"
	mvbeta "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1beta5"
)

// MarketKeeper is the subset of the market keeper needed by the deployment module.
type MarketKeeper interface {
	CreateOrder(ctx sdk.Context, id dv1.GroupID, spec dvbeta.GroupSpec, reclamation *dv1.DeploymentReclamation) (mvbeta.Order, error)
	GetParams(ctx sdk.Context) (mvbeta.Params, error)
	OnGroupClosed(ctx sdk.Context, id dv1.GroupID, state dvbeta.Group_State) error
}

// EscrowKeeper is the subset of the escrow keeper needed by the deployment module.
type EscrowKeeper interface {
	AccountCreate(ctx sdk.Context, id escrowid.Account, owner sdk.AccAddress, deposits []etypes.Depositor) error
	AccountDeposit(ctx sdk.Context, id escrowid.Account, deposits []etypes.Depositor) error
	AccountClose(ctx sdk.Context, id escrowid.Account) error
	AuthorizeDeposits(sctx sdk.Context, msg sdk.Msg) ([]etypes.Depositor, error)

	GetAccount(ctx sdk.Context, id escrowid.Account) (etypes.Account, error)
}

// AuthzKeeper is the subset of the authz keeper needed by the deployment module.
type AuthzKeeper interface {
	DeleteGrant(ctx context.Context, grantee sdk.AccAddress, granter sdk.AccAddress, msgType string) error
	GetGranteeGrantsByMsgType(ctx context.Context, grantee sdk.AccAddress, msgType string, onGrant authzkeeper.OnGrantFn)
}

type BankKeeper interface {
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	MintCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
	BurnCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
}

type OracleKeeper interface {
	GetAggregatedPrice(ctx sdk.Context, denom string) (sdkmath.LegacyDec, error)
}

type BMEKeeper interface {
	GetParams(sdk.Context) (bmetypes.Params, error)
	GetMintStatus(sdk.Context) (bmetypes.MintStatus, error)
}
