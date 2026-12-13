package app_test

import (
	"crypto/ecdh"
	"crypto/sha256"
	"slices"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/x/feegrant"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/stretchr/testify/require"

	"github.com/mirrorboards-aura/aura-chain-sdk/go/aura/names"
	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	xs3v1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xs3/v1"

	apptypes "github.com/mirrorboards-aura/aura-node/app/types"
)

// The world that the gas tests of `x s3 mb` share (bucket_create_gas_test.go, xs3_replica_steps_gas_test.go): the
// heaviest identity that a bucket can belong to, and the heaviest delegated hosting path that x can send its
// transactions through.

// heaviestNameLength is the longest length of the name of an organization for which a bucket of the longest
// name still has an address that fits xs3v1.MaxAddressLength (XS-5).
const heaviestNameLength = xs3v1.MaxAddressLength - len(xs3v1.AddressSeparator) - names.MaxLabelLength

// heaviestIdentity is the identity of the heaviest bucket: an organization with a name of the longest length
// and an encryption key, and in its space an owned identity with a label of the longest length, its own active
// key (the manager) and an encryption key.
type heaviestIdentity struct {
	org     organization
	manager cryptotypes.PrivKey // the active key of the owned identity, which pays its fees
	label   string
	id      uint64 // the id of the owned identity
}

func (h heaviestIdentity) managerAddr() sdk.AccAddress {
	return sdk.AccAddress(h.manager.PubKey().Address())
}

// x25519Key is a valid X25519 public key made from the seed.
func x25519Key(t *testing.T, seed string) []byte {
	t.Helper()

	sum := sha256.Sum256([]byte(seed))
	key, err := ecdh.X25519().NewPrivateKey(sum[:])
	require.NoError(t, err)

	return key.PublicKey().Bytes()
}

// newHeaviestIdentity creates the identity. The active key of the organization controls both identities, so it
// signs their encryption keys and the creation of the owned identity; the manager signs MsgAcceptKey, which makes
// its key the active key of the owned identity, and gets uact for its fees.
func newHeaviestIdentity(c *spendChain) heaviestIdentity {
	c.t.Helper()

	org := c.organization(strings.Repeat("o", heaviestNameLength))
	h := heaviestIdentity{org: org, manager: newKey("bucket-manager"), label: strings.Repeat("s", names.MaxLabelLength)}
	manager := h.managerAddr().String()

	setKey := func(name, seed string) {
		c.mustHandle(&identityv1.MsgSetEncryptionKey{
			Signer: org.addr.String(), Name: name, Key: x25519Key(c.t, seed), XRequireTee: &identityv1.MsgSetEncryptionKey_RequireTee{RequireTee: true},
		})
	}

	setKey(org.name, "organization-encryption")

	owned := &identityv1.MsgCreateOwnedIdentity{Signer: org.addr.String(), Label: h.label, ActiveKey: manager}
	res, err := c.app.MsgServiceRouter().Handler(owned)(c.ctx(), owned)
	require.NoError(c.t, err)

	var created identityv1.MsgCreateOwnedIdentityResponse
	require.NoError(c.t, c.app.AppCodec().Unmarshal(res.MsgResponses[0].Value, &created))

	h.id = created.IdentityId
	name := names.OwnedName(org.name, h.label)
	c.mustHandle(&identityv1.MsgAcceptKey{Key: manager, Name: name, Role: identityv1.KeyRole_KEY_ROLE_ACTIVE})
	setKey(name, "identity-encryption")
	require.NoError(c.t, fund(c.ctx(), c.app, h.managerAddr(), uact(1_000)))

	return h
}

// budgetPath builds the path of the shape under the budget of org: a root with shape.rules own rules (so that many
// counters on every budget of the path) and the gateway, shape.depth-1 descendants below it that take the whole
// share, and the attachment of the subject to the deepest budget with shape.gateways gateways, the last of them
// the real gateway and the others placeholder ids.
func (c *spendChain) budgetPath(org organization, shape gasShape, subject budgetv1.Subject, gateway uint64) {
	c.t.Helper()

	signer := org.addr.String()
	all := []budgetv1.Rule{
		{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_DAY, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_WEEK, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_MONTH, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
	}

	c.mustHandle(&budgetv1.MsgSetBudget{Signer: signer, Rules: all[:shape.rules], Gateways: []uint64{gateway}})

	for i := uint64(1); i < shape.depth; i++ {
		c.mustHandle(&budgetv1.MsgCreateBudget{Signer: signer, ParentId: i, Share: 100})
	}

	gateways := make([]uint64, 0, shape.gateways)
	for i := 0; i < shape.gateways-1; i++ {
		gateways = append(gateways, 1000+uint64(i))
	}

	c.mustHandle(&budgetv1.MsgAttach{Signer: signer, Subject: subject, BudgetId: shape.depth, Gateways: append(gateways, gateway)})
}

// actingKey is a delegated key of granter, the acting key of `x s3 mb`: it holds auth with an expiration 30 days
// after the block (`x grant create --expires` may set one; the record that MsgExec reads is longer with it) and a
// fee allowance of granter for its MsgExec with a spend limit and no expiration (x refuses an allowance with
// one). Its account exists with 1 uact.
func (c *spendChain) actingKey(granter sdk.AccAddress, auth authz.Authorization) (cryptotypes.PrivKey, sdk.AccAddress) {
	c.t.Helper()

	key := newKey("acting-key")
	addr := sdk.AccAddress(key.PubKey().Address())
	require.NoError(c.t, fund(c.ctx(), c.app, addr, uact(1)))

	expiry := c.ctx().BlockTime().Add(30 * 24 * time.Hour)
	require.NoError(c.t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), addr, granter, auth, &expiry))

	allowance, err := feegrant.NewAllowedMsgAllowance(&feegrant.BasicAllowance{SpendLimit: uact(1_000)}, []string{sdk.MsgTypeURL(&authz.MsgExec{})})
	require.NoError(c.t, err)
	require.NoError(c.t, c.app.Keepers.Cosmos.FeeGrant.GrantAllowance(c.ctx(), granter, addr, allowance))

	return key, addr
}

// hostingDelegation is the heaviest delegated hosting path: the acting key holds the HostingExecAuthorization of
// every type of ID-74 from the active key of the organization, whose budget subject is a service of the owned
// identity, attached to the deepest budget of the heaviest budget path (gasHeavy); the fee is the allowance of the
// active key. The counters of the path have been charged once, as on a path that has spent before.
type hostingDelegation struct {
	key     cryptotypes.PrivKey
	addr    sdk.AccAddress
	granter sdk.AccAddress // the active key of the organization, which pays the fee
	budget  uint64         // the deepest budget of the path, which the subject is attached to
	primed  int64          // the used total of that budget (and of the root) after the first charge
}

// exec is MsgExec of the acting key with msg.
func (d hostingDelegation) exec(msg sdk.Msg) sdk.Msg {
	exec := authz.NewMsgExec(d.addr, []sdk.Msg{msg})

	return &exec
}

// delegatePrimer is the amount of the first charge of the path, in uact: a tenth of the limits of the rules of
// budgetPath, so the counters hold numbers of the length they have on a path that has spent much.
const delegatePrimer = 100_000_000_000

// delegateHosting builds the delegation for the organization of h.
func (c *spendChain) delegateHosting(h heaviestIdentity) hostingDelegation {
	c.t.Helper()

	provider := c.organization("provider-corp")
	gateway := c.service(provider, "gateway")
	// The subject is the heaviest that x can name (`org/label:name`): a service of the owned identity with a name
	// of the longest length, whose lookups read the owned identity and its owner. The manager creates it; the
	// deposit comes from the hosting account of the organization.
	params, err := c.app.Keepers.Aura.Service.Params(c.ctx())
	require.NoError(c.t, err)
	require.NoError(c.t, fund(c.ctx(), c.app, h.org.hosted, sdk.NewCoins(params.ServiceDeposit)))

	service := &servicev1.MsgCreateService{
		Signer: h.managerAddr().String(), Name: strings.Repeat("v", names.MaxLabelLength), Kind: servicev1.KindXagent,
		CapabilitiesHash: make([]byte, servicev1.CapabilitiesHashLength),
	}
	res, err := c.app.MsgServiceRouter().Handler(service)(c.ctx(), service)
	require.NoError(c.t, err)

	var created servicev1.MsgCreateServiceResponse
	require.NoError(c.t, c.app.AppCodec().Unmarshal(res.MsgResponses[0].Value, &created))

	subject := serviceSubject(created.ServiceId)
	c.budgetPath(h.org, gasHeavy, subject, gateway)

	// One charge through the keeper puts the counters of every budget of the path in the store.
	require.NoError(c.t, c.app.Keepers.Aura.Budget.Charge(c.ctx(), h.org.id, &subject, sdk.NewInt64Coin(settlement, delegatePrimer)))

	types := slices.Sorted(slices.Values(apptypes.HostingMsgTypeURLs()))
	key, addr := c.actingKey(h.org.addr, &identityv1.HostingExecAuthorization{MsgTypeUrls: types, BudgetSubject: &subject})
	d := hostingDelegation{key: key, addr: addr, granter: h.org.addr, budget: gasHeavy.depth, primed: c.used(gasHeavy.depth)}
	require.EqualValues(c.t, delegatePrimer, d.primed)
	require.EqualValues(c.t, delegatePrimer, c.used(1), "the charge counts on the root of the path")

	return d
}
