package app

import (
	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	govkeeper "github.com/cosmos/cosmos-sdk/x/gov/keeper"

	holdkeeper "github.com/mirrorboards-aura/aura-node/x/hold/keeper"
	sinkkeeper "github.com/mirrorboards-aura/aura-node/x/sink/keeper"
)

// HandlerOptions extends the SDK's AnteHandler options
type HandlerOptions struct {
	ante.HandlerOptions
	CDC        codec.Codec
	GovKeeper  *govkeeper.Keeper
	HoldKeeper holdkeeper.Keeper
	// Budget are the keepers of the spending of budget grants (BU-30, BU-31).
	Budget BudgetSpending
}

// NewAnteHandler returns an AnteHandler that checks and increments sequence
// numbers, checks signatures & account numbers, and deducts fees from the first
// signer.
func NewAnteHandler(options HandlerOptions) (sdk.AnteHandler, error) {
	if options.AccountKeeper == nil {
		return nil, sdkerrors.ErrLogic.Wrap("account keeper is required for ante builder")
	}

	if options.BankKeeper == nil {
		return nil, sdkerrors.ErrLogic.Wrap("bank keeper is required for ante builder")
	}

	if options.SignModeHandler == nil {
		return nil, sdkerrors.ErrLogic.Wrap("sign mode handler is required for ante builder")
	}

	if options.SigGasConsumer == nil {
		return nil, sdkerrors.ErrLogic.Wrap("sig gas consumer handler is required for ante builder")
	}

	if options.GovKeeper == nil {
		return nil, sdkerrors.ErrLogic.Wrap("aura governance keeper is required for ante builder")
	}

	if options.FeegrantKeeper == nil {
		return nil, sdkerrors.ErrLogic.Wrap("aura feegrant keeper is required for ante builder")
	}

	if options.HoldKeeper == nil {
		return nil, sdkerrors.ErrLogic.Wrap("aura hold keeper is required for ante builder")
	}

	if options.CDC == nil {
		return nil, sdkerrors.ErrLogic.Wrap("codec is required for ante builder")
	}

	if err := options.Budget.validate(); err != nil {
		return nil, err
	}

	anteDecorators := []sdk.AnteDecorator{
		ante.NewSetUpContextDecorator(), // outermost AnteDecorator. SetUpContext must be called first
		ante.NewValidateBasicDecorator(),
		ante.NewTxTimeoutHeightDecorator(),
		ante.NewValidateMemoDecorator(options.AccountKeeper),
		sinkkeeper.NewDepositDecorator(),
		NewDirectSignerDecorator(options.CDC.InterfaceRegistry()),
		holdkeeper.NewFreezeDecorator(options.HoldKeeper, options.CDC),
		ante.NewConsumeGasForTxSizeDecorator(options.AccountKeeper),
		ante.NewDeductFeeDecorator(options.AccountKeeper, options.BankKeeper, options.FeegrantKeeper, nil),
		ante.NewSetPubKeyDecorator(options.AccountKeeper), // SetPubKeyDecorator must be called before all signature verification decorators
		ante.NewValidateSigCountDecorator(options.AccountKeeper),
		ante.NewSigGasConsumeDecorator(options.AccountKeeper, options.SigGasConsumer),
		ante.NewSigVerificationDecorator(options.AccountKeeper, options.SignModeHandler, options.SigVerifyOptions...),
		ante.NewIncrementSequenceDecorator(options.AccountKeeper),
		// Last, after the fee is taken: it measures the money of the hosting accounts before the messages.
		NewBudgetChargeDecorator(options.CDC.InterfaceRegistry(), options.Budget),
	}

	return sdk.ChainAnteDecorators(anteDecorators...), nil
}
