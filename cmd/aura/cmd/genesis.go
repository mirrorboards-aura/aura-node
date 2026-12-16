package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sdkmath "cosmossdk.io/math"
	crisistypes "github.com/cosmos/cosmos-sdk/x/crisis/types"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"
	"github.com/spf13/cobra"

	tmtypes "github.com/cometbft/cometbft/types"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/server"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/x/genutil"

	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	distributiontypes "github.com/cosmos/cosmos-sdk/x/distribution/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govtypesv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	slashingtypes "github.com/cosmos/cosmos-sdk/x/slashing/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
)

// PrepareGenesisCmd returns prepare-genesis cobra Command.
func PrepareGenesisCmd(defaultNodeHome string, mbm module.BasicManager) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "prepare-genesis <chain-id>",
		Short: "Prepare a fresh genesis file with initial setup",
		Long: `Prepare a fresh genesis file with initial setup.
It prepares a fresh genesis only, such as one written by genesis init. It refuses a genesis of aura export
(exported true in the staking genesis): that one is imported as it is. The check is not a full guard: an export
made without the staking module (--modules-to-export without staking) is not recognized.
Examples include:
	- Setting the chain id and the consensus params
	- Setting module initial params
	- Setting denom metadata
Example:
	aura prepare-genesis aura-1
	- Check input genesis:
		file is at ~/.aura/config/genesis.json
`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx := client.GetClientContextFromCmd(cmd)
			depCdc := clientCtx.Codec
			cdc := depCdc
			serverCtx := server.GetServerContextFromCmd(cmd)
			config := serverCtx.Config

			// read genesis file
			genFile := config.GenesisFile()
			appState, genDoc, err := genutiltypes.GenesisStateFromGenFile(genFile)
			if err != nil {
				return fmt.Errorf("failed to unmarshal genesis state: %w", err)
			}

			if err = refuseExportedGenesis(appState, cdc); err != nil {
				return err
			}

			chainID := args[0]

			// run Prepare Genesis
			appState, genDoc, err = PrepareGenesis(clientCtx, appState, genDoc, DefaultGenesisParams(), chainID)
			if err != nil {
				return err
			}

			// validate genesis state
			if err = mbm.ValidateGenesis(cdc, clientCtx.TxConfig, appState); err != nil {
				return fmt.Errorf("error validating genesis file: %s", err.Error())
			}

			// save genesis
			appStateJSON, err := json.Marshal(appState)
			if err != nil {
				return fmt.Errorf("failed to marshal application genesis state: %w", err)
			}

			genDoc.AppState = appStateJSON
			err = genutil.ExportGenesisFile(genDoc, genFile)

			return err
		},
	}

	cmd.Flags().String(flags.FlagHome, defaultNodeHome, "The application home directory")
	flags.AddQueryFlagsToCmd(cmd)

	return cmd
}

// refuseExportedGenesis returns an error when the staking genesis has exported true: the staking ExportGenesis
// sets the flag, so the genesis is one of aura export, which is imported as it is (prepare-genesis would reset
// its params, its genesis_time and its consensus params). initial_height is no sign of it: genesis init
// --initial-height writes a fresh genesis with a height above 1. An export without the staking module is not
// recognized.
func refuseExportedGenesis(appState map[string]json.RawMessage, cdc codec.Codec) error {
	if !stakingtypes.GetGenesisStateFromAppState(cdc, appState).Exported {
		return nil
	}

	return errors.New("genesis.json is an exported genesis (staking exported): prepare-genesis prepares a fresh genesis only; import an exported genesis as `aura export` wrote it")
}

func PrepareGenesis(clientCtx client.Context, appState map[string]json.RawMessage, genDoc *genutiltypes.AppGenesis, genesisParams GenesisParams, chainID string) (map[string]json.RawMessage, *genutiltypes.AppGenesis, error) {
	depCdc := clientCtx.Codec
	cdc := depCdc

	// chain params genesis
	genDoc.ChainID = chainID
	genDoc.GenesisTime = genesisParams.GenesisTime
	genDoc.Consensus.Params = genesisParams.ConsensusParams

	// ---
	// bank module genesis
	bankGenState := banktypes.GetGenesisStateFromAppState(depCdc, appState)
	bankGenState.DenomMetadata = genesisParams.NativeCoinMetadatas
	bankGenState.SendEnabled = []banktypes.SendEnabled{
		{Denom: sdkutil.DenomUakt, Enabled: true},
		{Denom: sdkutil.DenomUact, Enabled: false},
	}
	bankGenStateBz, err := cdc.MarshalJSON(bankGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal bank genesis state: %w", err)
	}
	appState[banktypes.ModuleName] = bankGenStateBz

	// staking module genesis
	stakingGenState := stakingtypes.GetGenesisStateFromAppState(depCdc, appState)
	stakingGenState.Params = genesisParams.StakingParams
	stakingGenStateBz, err := cdc.MarshalJSON(stakingGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal staking genesis state: %w", err)
	}
	appState[stakingtypes.ModuleName] = stakingGenStateBz

	// mint module genesis
	mintGenState := minttypes.DefaultGenesisState()
	mintGenState.Params = genesisParams.MintParams
	mintGenStateBz, err := cdc.MarshalJSON(mintGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal mint genesis state: %w", err)
	}
	appState[minttypes.ModuleName] = mintGenStateBz

	// distribution module genesis
	distributionGenState := distributiontypes.DefaultGenesisState()
	distributionGenState.Params = genesisParams.DistributionParams
	// TODO Set initial community pool
	distributionGenState.FeePool.CommunityPool = sdk.NewDecCoins()
	distributionGenStateBz, err := cdc.MarshalJSON(distributionGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal distribution genesis state: %w", err)
	}
	appState[distributiontypes.ModuleName] = distributionGenStateBz

	// gov module genesis
	govGenState := govtypesv1.DefaultGenesisState()
	govGenState.Params = &genesisParams.GovParams
	govGenStateBz, err := cdc.MarshalJSON(govGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal gov genesis state: %w", err)
	}
	appState[govtypes.ModuleName] = govGenStateBz

	// crisis module genesis
	crisisGenState := crisistypes.DefaultGenesisState()
	crisisGenState.ConstantFee = genesisParams.CrisisConstantFee
	// TODO Set initial community pool
	// distributionGenState.FeePool.CommunityPool = sdk.NewDecCoins()
	crisisGenStateBz, err := cdc.MarshalJSON(crisisGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal crisis genesis state: %w", err)
	}
	appState[crisistypes.ModuleName] = crisisGenStateBz

	// slashing module genesis
	slashingGenState := slashingtypes.DefaultGenesisState()
	slashingGenState.Params = genesisParams.SlashingParams
	slashingGenStateBz, err := cdc.MarshalJSON(slashingGenState)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal slashing genesis state: %w", err)
	}
	appState[slashingtypes.ModuleName] = slashingGenStateBz

	// return appState and genDoc
	return appState, genDoc, nil
}

type GenesisParams struct {
	StrategicReserveAccounts []banktypes.Balance

	ConsensusParams *tmtypes.ConsensusParams

	GenesisTime         time.Time
	NativeCoinMetadatas []banktypes.Metadata

	StakingParams      stakingtypes.Params
	MintParams         minttypes.Params
	DistributionParams distributiontypes.Params
	GovParams          govtypesv1.Params

	CrisisConstantFee sdk.Coin

	SlashingParams slashingtypes.Params
}

// BlockMaxGas is the gas a block may hold (K-58 in aura-research chain/index.typ): the least multiple of 10M that
// is at least 5 times the limit of the heaviest transaction of the gas tables, today the delegated
// MsgCloseDeployment of 16 deployments with full escrows (22.64M). It also caps the gas limit of one transaction,
// which the ante refuses above it.
const BlockMaxGas int64 = 120_000_000

// DefaultGenesisParams returns the params of a fresh genesis: the genesis time is the time of the call, and the
// expedited voting period of gov is half of the voting period (v1 validation requires it to be shorter).
func DefaultGenesisParams() GenesisParams {
	genParams := GenesisParams{}

	genParams.ConsensusParams = tmtypes.DefaultConsensusParams()
	genParams.ConsensusParams.Block.MaxGas = BlockMaxGas

	genParams.GenesisTime = time.Now()

	genParams.NativeCoinMetadatas = []banktypes.Metadata{
		{
			Description: "The native token of Aura",
			DenomUnits: []*banktypes.DenomUnit{
				{
					Denom:    sdkutil.DenomUakt,
					Exponent: 0,
					Aliases:  nil,
				},
				{
					Denom:    sdkutil.DenomAkt,
					Exponent: sdkutil.DenomUExponent,
					Aliases:  nil,
				},
			},
			Base:    sdkutil.DenomUakt,
			Display: sdkutil.DenomAkt,
			Name:    "Aura Native Token",
			Symbol:  "AKT",
		},
		{
			Description: "Aura Compute Token",
			DenomUnits: []*banktypes.DenomUnit{
				{
					Denom:    sdkutil.DenomUact,
					Exponent: 0,
				},
				{
					Denom:    sdkutil.DenomMact,
					Exponent: 3,
				},
				{
					Denom:    sdkutil.DenomAct,
					Exponent: 6,
				},
			},
			Base:    sdkutil.DenomUact,
			Display: sdkutil.DenomUact,
			Name:    "Aura Compute Token",
			Symbol:  "ACT",
		},
	}

	genParams.StakingParams = stakingtypes.DefaultParams()
	genParams.StakingParams.UnbondingTime = time.Hour * 24 * 7 * 2 // 2 weeks
	genParams.StakingParams.MaxValidators = 100
	genParams.StakingParams.BondDenom = genParams.NativeCoinMetadatas[0].Base
	genParams.StakingParams.MinCommissionRate = sdkmath.LegacyMustNewDecFromStr("0.05")

	genParams.MintParams = minttypes.DefaultParams()
	genParams.MintParams.MintDenom = genParams.NativeCoinMetadatas[0].Base

	genParams.DistributionParams = distributiontypes.DefaultParams()
	genParams.DistributionParams.CommunityTax = sdkmath.LegacyMustNewDecFromStr("0")
	genParams.DistributionParams.WithdrawAddrEnabled = true

	genParams.GovParams = govtypesv1.DefaultParams()
	maxDepositPeriod := time.Hour * 24 * 14 // 2 weeks
	votingPeriod := time.Second * 300       // 300 seconds
	genParams.GovParams.MaxDepositPeriod = &maxDepositPeriod
	genParams.GovParams.VotingPeriod = &votingPeriod
	genParams.GovParams.MinDeposit = sdk.NewCoins(sdk.NewCoin(
		genParams.NativeCoinMetadatas[0].Base,
		sdkmath.NewInt(1000000), // 1 AKT
	))

	// The expedited voting period derives from the voting period (half of it): v1 validation requires it to be
	// shorter, so a change of the one must not leave the other behind. The rest of the expedited params keep the
	// SDK defaults (the expedited deposit is 50 AKT, in the bond denom that sdkutil sets to uakt).
	expeditedVotingPeriod := votingPeriod / 2
	genParams.GovParams.ExpeditedVotingPeriod = &expeditedVotingPeriod
	genParams.GovParams.Quorum = sdkmath.LegacyMustNewDecFromStr("0.0000000001").String() // 0.00000001%

	genParams.CrisisConstantFee = sdk.NewCoin(
		genParams.NativeCoinMetadatas[0].Base,
		sdkmath.NewInt(500_000_000_000),
	)

	genParams.SlashingParams = slashingtypes.DefaultParams()
	genParams.SlashingParams.SignedBlocksWindow = int64(30000)                                 // 30000 blocks (~41 hr at 5 second blocks)
	genParams.SlashingParams.MinSignedPerWindow = sdkmath.LegacyMustNewDecFromStr("0.05")      // 5% minimum liveness
	genParams.SlashingParams.DowntimeJailDuration = time.Minute                                // 1 minute jail period
	genParams.SlashingParams.SlashFractionDoubleSign = sdkmath.LegacyMustNewDecFromStr("0.05") // 5% double sign slashing
	genParams.SlashingParams.SlashFractionDowntime = sdkmath.LegacyZeroDec()                   // 0% liveness slashing

	return genParams
}
