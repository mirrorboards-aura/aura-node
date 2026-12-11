//go:build e2e.integration

package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	sdktestutil "github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
	minttypes "github.com/cosmos/cosmos-sdk/x/mint/types"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	"github.com/mirrorboards-aura/aura-node/testutil"
	"github.com/mirrorboards-aura/aura-node/testutil/network"
)

const (
	identityDenom    = "uakt"
	identityTxGas    = 400_000
	identityGovGas   = 1_000_000
	identityFee      = 5_000
	identityGovFee   = 12_000
	identityFunds    = 20_000_000
	identityBigFunds = 1_000_000_000
	identityKind     = "kyc.basic"
)

// identityKeys names the keys of the scenario. The validator pays for governance
// and funds the others.
type identityKeys struct {
	control  sdk.AccAddress // control key of "alice"
	active   sdk.AccAddress // first active key of "alice"
	active2  sdk.AccAddress // active key of "alice" after the rotation
	owned    sdk.AccAddress // active key of "alice/shop"
	verifier sdk.AccAddress // control and active key of "verifier1"
}

// identityTestSuite runs the identity module inside the full app on a test
// network: ante handler, signed transactions, gov, gRPC and REST.
type identityTestSuite struct {
	*testutil.NetworkTestSuite

	cctx client.Context
	kr   keyring.Keyring
	keys identityKeys
}

// IdentityNetworkConfig returns a network with a short voting period for gov
// and with minting off, so the supply changes only by the burned prices.
func IdentityNetworkConfig() *network.Config {
	cfg := network.DefaultConfig(testutil.NewTestNetworkFixture,
		network.WithInterceptState(func(cdc codec.Codec, moduleName string, state json.RawMessage) json.RawMessage {
			switch moduleName {
			case govtypes.ModuleName:
				var gs govv1.GenesisState
				cdc.MustUnmarshalJSON(state, &gs)

				votingPeriod := 10 * time.Second
				gs.Params.VotingPeriod = &votingPeriod
				gs.Params.MinDeposit = sdk.NewCoins(sdk.NewInt64Coin(identityDenom, 10_000_000))

				return cdc.MustMarshalJSON(&gs)
			case minttypes.ModuleName:
				var gs minttypes.GenesisState
				cdc.MustUnmarshalJSON(state, &gs)

				gs.Minter.Inflation = sdkmath.LegacyZeroDec()
				gs.Params.InflationMin = sdkmath.LegacyZeroDec()
				gs.Params.InflationMax = sdkmath.LegacyZeroDec()
				gs.Params.InflationRateChange = sdkmath.LegacyZeroDec()

				return cdc.MustMarshalJSON(&gs)
			}

			return nil
		}),
	)
	cfg.NumValidators = 1

	return &cfg
}

func TestIntegrationIdentity(t *testing.T) {
	is := &identityTestSuite{}
	is.NetworkTestSuite = testutil.NewNetworkTestSuite(IdentityNetworkConfig(), is)

	suite.Run(t, is)
}

func (s *identityTestSuite) SetupSuite() {
	s.NetworkTestSuite.SetupSuite()

	s.cctx = s.Network().Validators[0].ClientCtx
	s.kr = keyring.NewInMemory(s.cctx.Codec)

	newKey := func(name string) sdk.AccAddress {
		info, _, err := s.kr.NewMnemonic(name, keyring.English, sdk.FullFundraiserPath, keyring.DefaultBIP39Passphrase, hd.Secp256k1)
		s.Require().NoError(err)

		addr, err := info.GetAddress()
		s.Require().NoError(err)

		return addr
	}

	s.keys = identityKeys{
		control:  newKey("control"),
		active:   newKey("active"),
		active2:  newKey("active2"),
		owned:    newKey("owned"),
		verifier: newKey("verifier"),
	}

	// A signer needs an account, so every key gets some funds.
	val := s.validatorSigner()
	send := func(to sdk.AccAddress, amount int64) sdk.Msg {
		return banktypes.NewMsgSend(val.addr, to, sdk.NewCoins(sdk.NewInt64Coin(identityDenom, amount)))
	}

	s.mustDeliver(identityTxGas*3, identityFee*3, signing.SignMode_SIGN_MODE_DIRECT,
		[]sdk.Msg{
			send(s.keys.control, identityBigFunds),
			send(s.keys.active, identityFunds),
			send(s.keys.active2, identityFunds),
			send(s.keys.owned, identityFunds),
			send(s.keys.verifier, identityBigFunds),
		},
		val,
	)
}

// identitySigner is a key of a keyring and its address.
type identitySigner struct {
	kr   keyring.Keyring
	name string
	addr sdk.AccAddress
}

func (s *identityTestSuite) signer(name string) identitySigner {
	info, err := s.kr.Key(name)
	s.Require().NoError(err)

	addr, err := info.GetAddress()
	s.Require().NoError(err)

	return identitySigner{kr: s.kr, name: name, addr: addr}
}

func (s *identityTestSuite) validatorSigner() identitySigner {
	val := s.Network().Validators[0]

	return identitySigner{kr: val.ClientCtx.Keyring, name: "node0", addr: val.Address}
}

// deliver signs msgs with every signer in the given mode, in the order of the
// signers, broadcasts the transaction and waits until a block holds it. The
// first signer pays the fee.
func (s *identityTestSuite) deliver(gas uint64, fee int64, mode signing.SignMode, msgs []sdk.Msg, signers ...identitySigner) *sdk.TxResponse {
	s.T().Helper()

	txb := s.cctx.TxConfig.NewTxBuilder()
	s.Require().NoError(txb.SetMsgs(msgs...))
	txb.SetGasLimit(gas)
	txb.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin(identityDenom, fee)))

	infos := make([]signing.SignatureV2, len(signers))
	numbers := make([]uint64, len(signers))

	for i, sg := range signers {
		num, seq, err := s.cctx.AccountRetriever.GetAccountNumberSequence(s.cctx, sg.addr)
		s.Require().NoError(err)

		info, err := sg.kr.Key(sg.name)
		s.Require().NoError(err)

		pub, err := info.GetPubKey()
		s.Require().NoError(err)

		numbers[i] = num
		infos[i] = signing.SignatureV2{
			PubKey:   pub,
			Data:     &signing.SingleSignatureData{SignMode: mode},
			Sequence: seq,
		}
	}

	// The first pass fills the signer infos, which the sign bytes of
	// SIGN_MODE_DIRECT cover.
	s.Require().NoError(txb.SetSignatures(infos...))

	for i, sg := range signers {
		data := authsigning.SignerData{
			ChainID:       s.Config().ChainID,
			AccountNumber: numbers[i],
			Sequence:      infos[i].Sequence,
			PubKey:        infos[i].PubKey,
			Address:       sg.addr.String(),
		}

		bz, err := authsigning.GetSignBytesAdapter(context.Background(), s.cctx.TxConfig.SignModeHandler(), mode, data, txb.GetTx())
		s.Require().NoError(err)

		sig, _, err := sg.kr.Sign(sg.name, bz, mode)
		s.Require().NoError(err)

		infos[i].Data = &signing.SingleSignatureData{SignMode: mode, Signature: sig}
	}

	s.Require().NoError(txb.SetSignatures(infos...))

	raw, err := s.cctx.TxConfig.TxEncoder()(txb.GetTx())
	s.Require().NoError(err)

	resp, err := s.cctx.WithBroadcastMode("sync").BroadcastTx(raw)
	s.Require().NoError(err)
	s.Require().Zerof(resp.Code, "CheckTx failed: %s", resp.RawLog)

	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		res, err := authtx.QueryTx(s.cctx, resp.TxHash)
		if err == nil {
			return res
		}

		time.Sleep(500 * time.Millisecond)
	}

	s.FailNow("transaction not included", resp.TxHash)

	return nil
}

// mustDeliver is deliver for a transaction that must succeed.
func (s *identityTestSuite) mustDeliver(gas uint64, fee int64, mode signing.SignMode, msgs []sdk.Msg, signers ...identitySigner) *sdk.TxResponse {
	s.T().Helper()

	res := s.deliver(gas, fee, mode, msgs, signers...)
	s.Require().Zerof(res.Code, "DeliverTx failed: %s", res.RawLog)

	return res
}

func (s *identityTestSuite) identityTx(mode signing.SignMode, msgs []sdk.Msg, signers ...identitySigner) *sdk.TxResponse {
	s.T().Helper()

	return s.mustDeliver(identityTxGas, identityFee, mode, msgs, signers...)
}

func (s *identityTestSuite) balance(addr sdk.AccAddress) sdkmath.Int {
	resp, err := banktypes.NewQueryClient(s.cctx).Balance(context.Background(), &banktypes.QueryBalanceRequest{
		Address: addr.String(),
		Denom:   identityDenom,
	})
	s.Require().NoError(err)

	return resp.Balance.Amount
}

func (s *identityTestSuite) supplyAt(height int64) sdkmath.Int {
	resp, err := banktypes.NewQueryClient(s.cctx.WithHeight(height)).SupplyOf(context.Background(), &banktypes.QuerySupplyOfRequest{
		Denom: identityDenom,
	})
	s.Require().NoError(err)

	return resp.Amount.Amount
}

func (s *identityTestSuite) supply() sdkmath.Int {
	resp, err := banktypes.NewQueryClient(s.cctx).SupplyOf(context.Background(), &banktypes.QuerySupplyOfRequest{
		Denom: identityDenom,
	})
	s.Require().NoError(err)

	return resp.Amount.Amount
}

func (s *identityTestSuite) queryIdentity(id uint64) identityv1.Identity {
	resp, err := identityv1.NewQueryClient(s.cctx).Identity(context.Background(), &identityv1.QueryIdentityRequest{IdentityId: id})
	s.Require().NoError(err)

	return resp.Identity
}

func burnedAmount(res *sdk.TxResponse) string {
	for _, ev := range res.Events {
		if ev.Type != banktypes.EventTypeCoinBurn {
			continue
		}

		for _, attr := range ev.Attributes {
			if attr.Key == sdk.AttributeKeyAmount {
				return attr.Value
			}
		}
	}

	return ""
}

func (s *identityTestSuite) TestIdentityScenario() {
	ctx := context.Background()
	val := s.Network().Validators[0]
	q := identityv1.NewQueryClient(s.cctx)
	uakt := func(amount int64) sdk.Coin { return sdk.NewInt64Coin(identityDenom, amount) }

	module := authtypes.NewModuleAddress(identityv1.ModuleName)
	control, active, active2, owned, verifier := s.signer("control"), s.signer("active"), s.signer("active2"), s.signer("owned"), s.signer("verifier")

	// Identifiers are assigned in order of creation.
	verifierID := identityv1.FirstIdentityID
	aliceID := verifierID + 1
	shopID := aliceID + 1

	s.Run("module account is blocked", func() {
		// Bank refuses plain sends to the module account.
		val := s.validatorSigner()
		res := s.deliver(identityTxGas, identityFee, signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{banktypes.NewMsgSend(val.addr, module, sdk.NewCoins(uakt(1)))}, val)
		s.Require().NotZero(res.Code)
		s.Require().Contains(res.RawLog, "not allowed to receive funds")
		s.Require().True(s.balance(module).IsZero())
	})

	s.Run("create the verifier identity", func() {
		before := s.balance(module)

		s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{&identityv1.MsgCreateIdentity{ControlKey: verifier.addr.String(), Name: "verifier1", ActiveKey: verifier.addr.String()}},
			verifier)

		got := s.queryIdentity(verifierID)
		s.Require().Equal("verifier1", got.Name)
		s.Require().Equal(verifier.addr.String(), got.ActiveKey)
		s.Require().Equal(before.Add(got.Deposit.Amount), s.balance(module))
	})

	var price, deposit sdk.Coin

	s.Run("name price query", func() {
		resp, err := q.NamePrice(ctx, &identityv1.QueryNamePriceRequest{Name: "alice"})
		s.Require().NoError(err)

		price, deposit = resp.Price, resp.Deposit
		s.Require().Equal(uakt(100_000_000), price) // five letters: 100 AKT
		s.Require().Equal(uakt(5_000_000), deposit)
	})

	s.Run("create a premium top-level identity with distinct keys (direct)", func() {
		moduleBefore := s.balance(module)
		controlBefore := s.balance(control.addr)

		res := s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{
				&identityv1.MsgCreateIdentity{ControlKey: control.addr.String(), Name: "alice", ActiveKey: active.addr.String()},
				&identityv1.MsgAcceptKey{Key: active.addr.String(), Name: "alice", Role: identityv1.KeyRole_KEY_ROLE_ACTIVE},
			},
			control, active)

		s.Require().Equal(price.String(), burnedAmount(res))

		got := s.queryIdentity(aliceID)
		s.Require().Equal(identityv1.IdentityStatus_IDENTITY_STATUS_ENABLED, got.Status)
		s.Require().Equal(control.addr.String(), got.ControlKey)
		s.Require().Equal(active.addr.String(), got.ActiveKey)
		s.Require().Empty(got.PendingActiveKey)
		s.Require().Equal(deposit, got.Deposit)

		// The control key paid the price, the deposit and the fee.
		paid := price.Amount.Add(deposit.Amount).AddRaw(identityFee)
		s.Require().Equal(controlBefore.Sub(paid), s.balance(control.addr))

		// The module account holds the deposit only; the price is burned.
		s.Require().Equal(moduleBefore.Add(deposit.Amount), s.balance(module))

		// The supply fell by the price, in the block of the transaction.
		s.Require().Equal(s.supplyAt(res.Height-1).Sub(price.Amount), s.supplyAt(res.Height))
	})

	s.Run("create an owned identity with its active key (amino)", func() {
		res := s.identityTx(signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON,
			[]sdk.Msg{
				&identityv1.MsgCreateOwnedIdentity{Signer: active.addr.String(), Label: "shop", ActiveKey: owned.addr.String()},
				&identityv1.MsgAcceptKey{Key: owned.addr.String(), Name: "alice/shop", Role: identityv1.KeyRole_KEY_ROLE_ACTIVE},
			},
			active, owned)
		s.Require().Empty(burnedAmount(res))

		got := s.queryIdentity(shopID)
		s.Require().Equal("alice/shop", got.Name)
		s.Require().Equal(aliceID, got.OwnerId)
		s.Require().Equal(owned.addr.String(), got.ActiveKey)
		s.Require().True(identityv1.IsEmptyCoin(got.Deposit))
	})

	s.Run("rotate the active key with the control key (direct)", func() {
		s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{
				&identityv1.MsgOfferKey{Signer: control.addr.String(), IdentityId: aliceID, Role: identityv1.KeyRole_KEY_ROLE_ACTIVE, Key: active2.addr.String()},
				&identityv1.MsgAcceptKey{Key: active2.addr.String(), Name: "alice", Role: identityv1.KeyRole_KEY_ROLE_ACTIVE},
			},
			control, active2)

		got := s.queryIdentity(aliceID)
		s.Require().Equal(active2.addr.String(), got.ActiveKey)
		s.Require().Equal(control.addr.String(), got.ControlKey)

		byKey, err := q.IdentityByActiveKey(ctx, &identityv1.QueryIdentityByActiveKeyRequest{Address: active2.addr.String()})
		s.Require().NoError(err)
		s.Require().Equal(aliceID, byKey.Identity.Id)

		_, err = q.IdentityByActiveKey(ctx, &identityv1.QueryIdentityByActiveKeyRequest{Address: active.addr.String()})
		s.Require().Error(err, "the old active key keeps no identity")
	})

	s.Run("disable and enable the owned identity", func() {
		s.identityTx(signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON,
			[]sdk.Msg{&identityv1.MsgDisableIdentity{Signer: active2.addr.String(), IdentityId: shopID}}, active2)
		s.Require().Equal(identityv1.IdentityStatus_IDENTITY_STATUS_DISABLED, s.queryIdentity(shopID).Status)

		s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{&identityv1.MsgEnableIdentity{Signer: active2.addr.String(), IdentityId: shopID}}, active2)
		s.Require().Equal(identityv1.IdentityStatus_IDENTITY_STATUS_ENABLED, s.queryIdentity(shopID).Status)
	})

	s.Run("governance recognizes the verifier", func() {
		gov := authtypes.NewModuleAddress(govtypes.ModuleName)
		proposer := s.validatorSigner()

		prop, err := govv1.NewMsgSubmitProposal(
			[]sdk.Msg{&identityv1.MsgSetVerifier{Authority: gov.String(), IdentityId: verifierID, Kinds: []string{identityKind}}},
			sdk.NewCoins(uakt(10_000_000)), proposer.addr.String(), "", "recognize verifier1", "recognize verifier1", false)
		s.Require().NoError(err)

		res := s.mustDeliver(identityGovGas, identityGovFee, signing.SignMode_SIGN_MODE_DIRECT, []sdk.Msg{prop}, proposer)

		var proposalID uint64
		for _, ev := range res.Events {
			if ev.Type != "submit_proposal" {
				continue
			}
			for _, attr := range ev.Attributes {
				if attr.Key == "proposal_id" {
					proposalID, err = strconv.ParseUint(attr.Value, 10, 64)
					s.Require().NoError(err)
				}
			}
		}
		s.Require().NotZero(proposalID)

		s.mustDeliver(identityGovGas, identityGovFee, signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{govv1.NewMsgVote(proposer.addr, proposalID, govv1.OptionYes, "")}, proposer)

		gq := govv1.NewQueryClient(s.cctx)
		s.Require().Eventually(func() bool {
			resp, err := gq.Proposal(ctx, &govv1.QueryProposalRequest{ProposalId: proposalID})
			if err != nil {
				return false
			}
			s.Require().NotEqual(govv1.StatusFailed, resp.Proposal.Status, "proposal failed: %s", resp.Proposal.FailedReason)
			s.Require().NotEqual(govv1.StatusRejected, resp.Proposal.Status)

			return resp.Proposal.Status == govv1.StatusPassed
		}, 60*time.Second, time.Second)

		vresp, err := q.Verifier(ctx, &identityv1.QueryVerifierRequest{IdentityId: verifierID})
		s.Require().NoError(err)
		s.Require().Equal([]string{identityKind}, vresp.Verifier.Kinds)
	})

	s.Run("attest the owned identity", func() {
		hash := make([]byte, 32)
		for i := range hash {
			hash[i] = byte(i + 1)
		}

		s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{&identityv1.MsgAttest{Signer: verifier.addr.String(), SubjectId: shopID, Kind: identityKind, ContentHash: hash}},
			verifier)

		resp, err := q.Attestation(ctx, &identityv1.QueryAttestationRequest{SubjectId: shopID, Kind: identityKind, IssuerId: verifierID})
		s.Require().NoError(err)
		s.Require().True(resp.Valid)
		s.Require().Equal(hash, resp.Attestation.ContentHash)
	})

	s.Run("queries over gRPC and REST", func() {
		// The node's gRPC server, not the client context.
		conn, err := grpc.NewClient(val.AppConfig.GRPC.Address,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithDefaultCallOptions(grpc.ForceCodec(codec.NewProtoCodec(s.cctx.InterfaceRegistry).GRPCCodec())))
		s.Require().NoError(err)
		defer conn.Close()

		gq := identityv1.NewQueryClient(conn)

		byName, err := gq.IdentityByName(ctx, &identityv1.QueryIdentityByNameRequest{Name: "alice/shop"})
		s.Require().NoError(err)
		s.Require().Equal(shopID, byName.Identity.Id)

		owned, err := gq.OwnedIdentities(ctx, &identityv1.QueryOwnedIdentitiesRequest{OwnerId: aliceID})
		s.Require().NoError(err)
		s.Require().Len(owned.Identities, 1)

		byControl, err := gq.IdentitiesByControlKey(ctx, &identityv1.QueryIdentitiesByControlKeyRequest{Address: s.keys.control.String()})
		s.Require().NoError(err)
		s.Require().Len(byControl.Identities, 1)
		s.Require().Equal(aliceID, byControl.Identities[0].Id)

		subject, err := gq.AttestationsBySubject(ctx, &identityv1.QueryAttestationsBySubjectRequest{SubjectId: shopID})
		s.Require().NoError(err)
		s.Require().Len(subject.Entries, 1)
		s.Require().True(subject.Entries[0].Valid)

		// The REST gateway under /aura/identity/v1.
		var rest identityv1.QueryIdentityResponse

		bz, err := sdktestutil.GetRequest(fmt.Sprintf("%s/aura/identity/v1/names/alice", val.APIAddress))
		s.Require().NoError(err)
		s.Require().NoError(s.cctx.Codec.UnmarshalJSON(bz, &rest))
		s.Require().Equal(aliceID, rest.Identity.Id)
		s.Require().Equal(active2.addr.String(), rest.Identity.ActiveKey)

		var att identityv1.QueryAttestationResponse

		bz, err = sdktestutil.GetRequest(fmt.Sprintf("%s/aura/identity/v1/attestations/%d/%s/%d", val.APIAddress, shopID, identityKind, verifierID))
		s.Require().NoError(err)
		s.Require().NoError(s.cctx.Codec.UnmarshalJSON(bz, &att))
		s.Require().True(att.Valid)
	})

	s.Run("delete the owned identity, then the top-level one, and get the deposit back", func() {
		s.identityTx(signing.SignMode_SIGN_MODE_DIRECT,
			[]sdk.Msg{&identityv1.MsgDeleteIdentity{Signer: active2.addr.String(), IdentityId: shopID}}, active2)
		s.Require().Equal(identityv1.IdentityStatus_IDENTITY_STATUS_DELETED, s.queryIdentity(shopID).Status)

		moduleBefore := s.balance(module)
		controlBefore := s.balance(control.addr)
		supplyBefore := s.supply()

		s.identityTx(signing.SignMode_SIGN_MODE_LEGACY_AMINO_JSON,
			[]sdk.Msg{&identityv1.MsgDeleteIdentity{Signer: control.addr.String(), IdentityId: aliceID}}, control)

		got := s.queryIdentity(aliceID)
		s.Require().Equal(identityv1.IdentityStatus_IDENTITY_STATUS_DELETED, got.Status)
		s.Require().Empty(got.ControlKey)
		s.Require().Empty(got.ActiveKey)

		s.Require().Equal(controlBefore.Add(deposit.Amount).SubRaw(identityFee), s.balance(control.addr))
		s.Require().Equal(moduleBefore.Sub(deposit.Amount), s.balance(module))
		s.Require().Equal(supplyBefore, s.supply(), "a refund neither mints nor burns")

		// The module account keeps the deposit of the verifier identity.
		s.Require().Equal(s.queryIdentity(verifierID).Deposit.Amount, s.balance(module))
	})
}
