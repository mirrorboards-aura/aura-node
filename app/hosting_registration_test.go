package app_test

import (
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"

	bmetypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/bme/v1"
	certv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/cert/v1"
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"
	"github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	aura "github.com/mirrorboards-aura/aura-node/app"
	apptypes "github.com/mirrorboards-aura/aura-node/app/types"
)

// hostingIdentityName is the name of the identity of the tests.
const hostingIdentityName = "acme-corp"

// hostingSetup is an app with the identity acme-corp, whose control and active key is the address 1.
type hostingSetup struct {
	t      *testing.T
	app    *aura.AuraApp
	ctx    sdk.Context
	owner  sdk.AccAddress
	id     uint64
	hosted sdk.AccAddress
}

func newHostingSetup(t *testing.T) *hostingSetup {
	t.Helper()

	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	ctx := app.NewContext(false).WithBlockHeader(cmtproto.Header{ChainID: "aura-1", Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()})
	owner := sdk.AccAddress([]byte{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1})

	s := &hostingSetup{t: t, app: app, ctx: ctx, owner: owner}

	ik := app.Keepers.Aura.Identity
	params, err := ik.Params(ctx)
	require.NoError(t, err)

	price, deposit, err := params.NamePrice(hostingIdentityName)
	require.NoError(t, err)
	require.NoError(t, fund(ctx, app, owner, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, s.send(&identityv1.MsgCreateIdentity{ControlKey: owner.String(), Name: hostingIdentityName, ActiveKey: owner.String()}))

	identity, err := ik.IdentityByName(ctx, hostingIdentityName)
	require.NoError(t, err)

	s.id, s.hosted = identity.Id, ik.HostingAccount(identity.Id)

	return s
}

func (s *hostingSetup) send(msg sdk.Msg) error {
	s.t.Helper()

	handler := s.app.MsgServiceRouter().Handler(msg)
	require.NotNil(s.t, handler, "%T", msg)

	_, err := handler(s.ctx, msg)

	return err
}

func (s *hostingSetup) delete() error {
	return s.send(&identityv1.MsgDeleteIdentity{Signer: s.owner.String(), IdentityId: s.id})
}

// offerIdentityMode offers the control key to a buyer in the IDENTITY mode and returns its
// acceptance.
func (s *hostingSetup) offerIdentityMode() *identityv1.MsgAcceptKey {
	s.t.Helper()

	buyer := sdk.AccAddress([]byte{2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2})
	refund := sdk.AccAddress([]byte{3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3})
	mode := identityv1.TransferMode_TRANSFER_MODE_IDENTITY

	require.NoError(s.t, s.send(&identityv1.MsgOfferKey{
		Signer: s.owner.String(), IdentityId: s.id, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		Key: buyer.String(), TransferMode: mode, RefundAddress: refund.String(),
	}))

	return &identityv1.MsgAcceptKey{
		Key: buyer.String(), Name: hostingIdentityName, Role: identityv1.KeyRole_KEY_ROLE_CONTROL,
		TransferMode: mode, RefundAddress: refund.String(),
	}
}

// ID-35, ID-71: an open deployment of the hosting account holds the identity and blocks the IDENTITY
// takeover, and the first entry of the deployments of the account is enough; a closed one does not.
func TestHostingAccount_AnOpenDeploymentHoldsAndBlocks(t *testing.T) {
	s := newHostingSetup(t)
	accept := s.offerIdentityMode()

	deployment := dv1.Deployment{ID: dv1.DeploymentID{Owner: s.hosted.String(), DSeq: 7}, State: dv1.DeploymentActive}
	require.NoError(t, s.app.Keepers.Aura.Deployment.Create(s.ctx, deployment, nil))

	require.ErrorIs(t, s.delete(), identityv1.ErrIdentityHoldsObjects)
	require.ErrorIs(t, s.send(accept), identityv1.ErrTransferBlocked)

	require.NoError(t, s.app.Keepers.Aura.Deployment.CloseDeployment(s.ctx, deployment))

	require.NoError(t, s.send(accept), "the closed deployment does not block")
}

// ID-35, ID-71: a swap in progress with the hosting account as the source holds the identity and
// blocks the IDENTITY takeover, in each direction.
func TestHostingAccount_ASwapInProgressHoldsAndBlocks(t *testing.T) {
	for _, direction := range [][2]string{{sdkutil.DenomUakt, sdkutil.DenomUact}, {sdkutil.DenomUact, sdkutil.DenomUakt}} {
		s := newHostingSetup(t)
		accept := s.offerIdentityMode()

		id := bmetypes.LedgerRecordID{Denom: direction[0], ToDenom: direction[1], Source: s.hosted.String(), Height: 1, Sequence: 1}
		require.NoError(t, s.app.Keepers.Aura.Bme.AddLedgerPendingRecord(s.ctx, id, bmetypes.LedgerPendingRecord{
			Owner: s.hosted.String(), To: s.hosted.String(), CoinsToBurn: sdk.NewInt64Coin(direction[0], 1), DenomToMint: direction[1],
		}))

		require.ErrorIs(t, s.delete(), identityv1.ErrIdentityHoldsObjects, direction)
		require.ErrorIs(t, s.send(accept), identityv1.ErrTransferBlocked, direction)
	}
}

// ID-74: the application gives the keeper the closed list of the messages of the tenant, each with a
// handler in the router, and none of the messages of x/cert, of providers or of governance.
func TestHostingAccount_TheListIsRoutedAndClosed(t *testing.T) {
	s := newHostingSetup(t)

	list := apptypes.HostingMsgTypeURLs()
	require.Len(t, list, 15)
	require.Contains(t, list, sdk.MsgTypeURL(&xs3v1.MsgCreateBucket{}))
	require.Contains(t, list, sdk.MsgTypeURL(&xs3v1.MsgDeclareReplica{}))

	for _, url := range list {
		require.NotNil(t, s.app.MsgServiceRouter().HandlerByTypeURL(url), url)
	}

	for _, url := range []string{
		sdk.MsgTypeURL(&certv1.MsgCreateCertificate{}),
		"/aura.identity.v1.MsgHostingExec",
		"/aura.market.v1beta5.MsgCreateBid",
		"/aura.deployment.v1beta4.MsgUpdateParams",
		"/cosmos.bank.v1beta1.MsgMultiSend",
	} {
		require.NotContains(t, list, url)
	}
}

// ID-74: MsgHostingExec through the router of the app moves the money of the hosting account with
// the active key of the identity, and refuses a message of x/cert.
func TestHostingAccount_HostingExecRunsInTheApp(t *testing.T) {
	s := newHostingSetup(t)

	amount := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100))
	require.NoError(t, fund(s.ctx, s.app, s.hosted, amount))

	to := sdk.AccAddress([]byte{4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4})
	packed, err := codectypes.NewAnyWithValue(banktypes.NewMsgSend(s.hosted, to, amount))
	require.NoError(t, err)

	require.NoError(t, s.send(&identityv1.MsgHostingExec{Signer: s.owner.String(), IdentityId: s.id, Msgs: []*codectypes.Any{packed}}))
	require.True(t, s.app.Keepers.Cosmos.Bank.GetBalance(s.ctx, to, sdkutil.DenomUakt).Amount.Equal(amount[0].Amount))
	require.NoError(t, s.delete(), "the account is empty: nothing holds the identity")

	cert, err := codectypes.NewAnyWithValue(&certv1.MsgCreateCertificate{Owner: s.hosted.String()})
	require.NoError(t, err)

	err = s.send(&identityv1.MsgHostingExec{Signer: s.owner.String(), IdentityId: s.id, Msgs: []*codectypes.Any{cert}})
	require.ErrorIs(t, err, identityv1.ErrInvalidHostingMsg)
}

// ID-80, ID-82: the app codec knows both authorizations as authz.Authorization.
func TestHostingAccount_TheCodecKnowsTheAuthorizations(t *testing.T) {
	registry := newHostingSetup(t).app.InterfaceRegistry()

	for _, auth := range []authz.Authorization{
		&identityv1.HostingExecAuthorization{MsgTypeUrls: []string{"/cosmos.bank.v1beta1.MsgSend"}},
		&identityv1.PlanAuthorization{MsgTypeUrl: "/aura.identity.v1.MsgOfferKey", Count: 1},
	} {
		packed, err := codectypes.NewAnyWithValue(auth)
		require.NoError(t, err)

		var decoded authz.Authorization
		require.NoError(t, registry.UnpackAny(&codectypes.Any{TypeUrl: packed.TypeUrl, Value: packed.Value}, &decoded), packed.TypeUrl)
		require.Equal(t, auth.MsgTypeURL(), decoded.MsgTypeURL())
	}
}

// ID-80, ID-82 on the real authz keeper: a grantee executes MsgHostingExec for the owner under a
// HostingExecAuthorization that lists the inner type, and under a PlanAuthorization that holds the
// hash of the message; the grants are stored, serialized and consumed as authz does.
func TestHostingAccount_AuthzGrantsNarrowMsgHostingExec(t *testing.T) {
	s := newHostingSetup(t)

	amount := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 100))
	require.NoError(t, fund(s.ctx, s.app, s.hosted, amount))

	grantee := sdk.AccAddress([]byte{5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5})
	to := sdk.AccAddress([]byte{4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4})
	one := sdk.NewCoins(sdk.NewInt64Coin(sdkutil.DenomUakt, 1))

	hostingExec := func(msgs ...sdk.Msg) *identityv1.MsgHostingExec {
		anys := make([]*codectypes.Any, len(msgs))
		for i, m := range msgs {
			packed, err := codectypes.NewAnyWithValue(m)
			require.NoError(t, err)

			anys[i] = packed
		}

		return &identityv1.MsgHostingExec{Signer: s.owner.String(), IdentityId: s.id, Msgs: anys}
	}

	ak := s.app.Keepers.Cosmos.Authz
	grant := func(a authz.Authorization) {
		require.NoError(t, ak.SaveGrant(s.ctx, grantee, s.owner, a, nil))
	}
	dispatch := func(msg sdk.Msg) error {
		_, err := ak.DispatchActions(s.ctx, grantee, []sdk.Msg{msg})
		return err
	}

	// A HostingExecAuthorization with MsgSend only: a send passes, a deposit does not.
	grant(&identityv1.HostingExecAuthorization{MsgTypeUrls: []string{sdk.MsgTypeURL(&banktypes.MsgSend{})}})
	require.NoError(t, dispatch(hostingExec(banktypes.NewMsgSend(s.hosted, to, one))))
	require.True(t, s.app.Keepers.Cosmos.Bank.GetBalance(s.ctx, to, sdkutil.DenomUakt).Amount.Equal(one[0].Amount))

	err := dispatch(hostingExec(&bmetypes.MsgBurnACT{Owner: s.hosted.String(), To: s.hosted.String(), CoinsToBurn: sdk.NewInt64Coin(sdkutil.DenomUact, 1)}))
	require.ErrorIs(t, err, identityv1.ErrNotAllowed)

	// A PlanAuthorization for one hash replaces the grant of the type; it is consumed by the message.
	planned := hostingExec(banktypes.NewMsgSend(s.hosted, to, one))
	sum, err := identityv1.PlanMsgHash(planned)
	require.NoError(t, err)

	other := hostingExec(banktypes.NewMsgSend(s.hosted, to, amount))

	grant(&identityv1.PlanAuthorization{MsgTypeUrl: identityv1.HostingExecTypeURL, MsgHashes: [][]byte{sum}})
	require.ErrorIs(t, dispatch(other), identityv1.ErrNotAllowed)
	require.NoError(t, dispatch(planned))
	require.ErrorIs(t, dispatch(planned), authz.ErrNoAuthorizationFound, "the grant was deleted with its last hash")
}

// ID-74, XS-59: MsgCreateBucket goes through MsgHostingExec of the identity and takes its deposit
// from the hosting account; the hosting account of another identity as the signer is a malformed
// inner message (code 26).
func TestHostingAccount_CreateBucketThroughHostingExec(t *testing.T) {
	s := newHostingSetup(t)

	params, err := s.app.Keepers.Aura.Xs3.Params(s.ctx)
	require.NoError(t, err)
	require.NoError(t, fund(s.ctx, s.app, s.hosted, sdk.NewCoins(params.BucketDeposit)))

	stranger := identityv1.HostingAccountAddress(s.id + 100)
	require.NoError(t, fund(s.ctx, s.app, stranger, sdk.NewCoins(params.BucketDeposit)))

	create := func(signer sdk.AccAddress, name string) *identityv1.MsgHostingExec {
		packed, err := codectypes.NewAnyWithValue(&xs3v1.MsgCreateBucket{
			Signer: signer.String(), IdentityId: s.id, Name: name, Custody: identityv1.Custody_CUSTODY_PLATFORM,
			XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: false}, MinCopies: 1,
		})
		require.NoError(t, err)

		return &identityv1.MsgHostingExec{Signer: s.owner.String(), IdentityId: s.id, Msgs: []*codectypes.Any{packed}}
	}

	err = s.send(create(stranger, "docs"))
	require.ErrorIs(t, err, identityv1.ErrInvalidHostingMsg)
	require.EqualValues(t, 26, identityv1.ErrInvalidHostingMsg.ABCICode())

	require.NoError(t, s.send(create(s.hosted, "docs")))
	require.Empty(t, s.app.Keepers.Cosmos.Bank.GetAllBalances(s.ctx, s.hosted), "the deposit left the hosting account")
	require.NoError(t, s.app.Keepers.Aura.Xs3.CheckInvariants(s.ctx))
}

// ID-74, XS-59: the hosting account of organization A pays only for the buckets of organization A.
// A MsgCreateBucket inside MsgHostingExec of A that names the identity of organization B, or one of
// its agents, is refused by xs3 (ErrNotAllowed) because the signer is not the hosting account of
// that organization; the hosting account of B inside it is a malformed inner message (code 26); the
// owner of A cannot send MsgHostingExec for the identity of B at all (ErrNotAllowed of identity). No
// case moves a coin of either hosting account or creates a bucket, and B creates its own bucket.
func TestHostingAccount_TheBucketBoundaryBetweenOrganizations(t *testing.T) {
	a := newHostingSetup(t)
	ik := a.app.Keepers.Aura.Identity

	params, err := a.app.Keepers.Aura.Xs3.Params(a.ctx)
	require.NoError(t, err)

	identityParams, err := ik.Params(a.ctx)
	require.NoError(t, err)

	// Organization B has the owner 2, and its agent b/agent is owned by it.
	ownerB := sdk.AccAddress([]byte{4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4})
	price, deposit, err := identityParams.NamePrice("other-corp")
	require.NoError(t, err)
	require.NoError(t, fund(a.ctx, a.app, ownerB, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, a.send(&identityv1.MsgCreateIdentity{ControlKey: ownerB.String(), Name: "other-corp", ActiveKey: ownerB.String()}))

	other, err := ik.IdentityByName(a.ctx, "other-corp")
	require.NoError(t, err)

	handler := a.app.MsgServiceRouter().Handler(&identityv1.MsgCreateOwnedIdentity{})
	require.NotNil(t, handler)
	created, err := handler(a.ctx, &identityv1.MsgCreateOwnedIdentity{Signer: ownerB.String(), Label: "agent"})
	require.NoError(t, err)

	var agent identityv1.MsgCreateOwnedIdentityResponse
	require.NoError(t, a.app.AppCodec().Unmarshal(created.MsgResponses[0].Value, &agent))

	hostedB := ik.HostingAccount(other.Id)
	require.NoError(t, fund(a.ctx, a.app, a.hosted, sdk.NewCoins(params.BucketDeposit)))
	require.NoError(t, fund(a.ctx, a.app, hostedB, sdk.NewCoins(params.BucketDeposit)))

	balanceA := a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, a.hosted)
	balanceB := a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, hostedB)

	exec := func(sender sdk.AccAddress, execIdentity uint64, inner sdk.AccAddress, innerIdentity uint64, name string) *identityv1.MsgHostingExec {
		packed, err := codectypes.NewAnyWithValue(&xs3v1.MsgCreateBucket{
			Signer: inner.String(), IdentityId: innerIdentity, Name: name, Custody: identityv1.Custody_CUSTODY_PLATFORM,
			XRequireTee: &xs3v1.MsgCreateBucket_RequireTee{RequireTee: false}, MinCopies: 1,
		})
		require.NoError(t, err)

		return &identityv1.MsgHostingExec{Signer: sender.String(), IdentityId: execIdentity, Msgs: []*codectypes.Any{packed}}
	}

	untouched := func(step string) {
		t.Helper()

		require.Equal(t, balanceA, a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, a.hosted), "%s: hosting account of A", step)
		require.Equal(t, balanceB, a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, hostedB), "%s: hosting account of B", step)

		_, err := a.app.Keepers.Aura.Xs3.Bucket(a.ctx, 1)
		require.ErrorIs(t, err, xs3v1.ErrBucketNotFound, "%s: no bucket exists", step)
	}

	// The hosting account of A signs inside, but the identity is that of B or of its agent.
	require.ErrorIs(t, a.send(exec(a.owner, a.id, a.hosted, other.Id, "docs")), xs3v1.ErrNotAllowed)
	untouched("identity of B")

	require.ErrorIs(t, a.send(exec(a.owner, a.id, a.hosted, agent.IdentityId, "docs")), xs3v1.ErrNotAllowed)
	untouched("agent of B")

	// The hosting account of B signs inside MsgHostingExec of A.
	for _, identity := range []uint64{a.id, other.Id, agent.IdentityId} {
		err = a.send(exec(a.owner, a.id, hostedB, identity, "docs"))
		require.ErrorIs(t, err, identityv1.ErrInvalidHostingMsg, "identity %d", identity)
		require.EqualValues(t, 26, identityv1.ErrInvalidHostingMsg.ABCICode())
		untouched("hosting account of B inside A")
	}

	// The owner of A sends MsgHostingExec for the identity of B.
	require.ErrorIs(t, a.send(exec(a.owner, other.Id, hostedB, other.Id, "docs")), identityv1.ErrNotAllowed)
	untouched("owner of A for B")

	// Control: B creates a bucket for its agent from its own hosting account.
	require.NoError(t, a.send(exec(ownerB, other.Id, hostedB, agent.IdentityId, "docs")))

	bucket, err := a.app.Keepers.Aura.Xs3.Bucket(a.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, agent.IdentityId, bucket.IdentityId)
	require.Equal(t, balanceA, a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, a.hosted), "hosting account of A is untouched")
	require.Empty(t, a.app.Keepers.Cosmos.Bank.GetAllBalances(a.ctx, hostedB), "the deposit left the hosting account of B")
	require.NoError(t, a.app.Keepers.Aura.Xs3.CheckInvariants(a.ctx))
}
