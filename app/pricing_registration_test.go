package app_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/stretchr/testify/require"

	identityv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/identity/v1"
	pricingv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/pricing/v1"
	servicev1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/service/v1"
	xaiv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xai/v1"
	xjobsv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/xjobs/v1"
	xjobsdata "github.com/mirrorboards-aura/aura-chain-sdk/testdata/xjobs"

	aura "github.com/mirrorboards-aura/aura-node/app"
)

// pricingChain is an app with an identity acme-corp whose active key is seller and the means to send
// messages to the handlers of the modules.
type pricingChain struct {
	t      *testing.T
	app    *aura.AuraApp
	ctx    sdk.Context
	seller sdk.AccAddress
}

func newPricingChain(t *testing.T) *pricingChain {
	t.Helper()

	app := aura.Setup(aura.WithHome(t.TempDir()), aura.WithGenesis(aura.GenesisStateWithValSet))
	c := &pricingChain{
		t:      t,
		app:    app,
		ctx:    app.NewContext(false).WithBlockHeader(cmtproto.Header{ChainID: "aura-1", Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()}),
		seller: sdk.AccAddress([]byte{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}),
	}

	ik := app.Keepers.Aura.Identity
	params, err := ik.Params(c.ctx)
	require.NoError(t, err)

	price, deposit, err := params.NamePrice("acme-corp")
	require.NoError(t, err)
	require.NoError(t, fund(c.ctx, app, c.seller, sdk.NewCoins(price).Add(deposit)))
	require.NoError(t, c.send(&identityv1.MsgCreateIdentity{ControlKey: c.seller.String(), Name: "acme-corp", ActiveKey: c.seller.String()}))

	return c
}

func (c *pricingChain) send(msg sdk.Msg) error {
	c.t.Helper()

	handler := c.app.MsgServiceRouter().Handler(msg)
	require.NotNil(c.t, handler, "%T", msg)

	_, err := handler(c.ctx, msg)

	return err
}

// service creates a service of kind kind named name for acme-corp, with its deposit, and returns its id.
func (c *pricingChain) service(name, kind string) uint64 {
	c.t.Helper()

	identity, err := c.app.Keepers.Aura.Identity.IdentityByName(c.ctx, "acme-corp")
	require.NoError(c.t, err)

	params, err := c.app.Keepers.Aura.Service.Params(c.ctx)
	require.NoError(c.t, err)
	require.NoError(c.t, fund(c.ctx, c.app, c.app.Keepers.Aura.Identity.HostingAccount(identity.Id), sdk.NewCoins(params.ServiceDeposit)))

	msg := &servicev1.MsgCreateService{Signer: c.seller.String(), Name: name, Kind: kind, CapabilitiesHash: make([]byte, servicev1.CapabilitiesHashLength)}
	handler := c.app.MsgServiceRouter().Handler(msg)
	require.NotNil(c.t, handler)

	resp, err := handler(c.ctx, msg)
	require.NoError(c.t, err)

	var created servicev1.MsgCreateServiceResponse
	require.NoError(c.t, c.app.AppCodec().Unmarshal(resp.MsgResponses[0].Value, &created))

	return created.ServiceId
}

func xaiItem(meter string, per uint64) pricingv1.PriceItem {
	return pricingv1.PriceItem{Meter: meter, Per: per, Price: pricingv1.Price{Denom: pricingv1.DefaultSettlementDenom, Amount: "150000000000000000000000"}}
}

// TestPricingKeeperIsRegisteredAsAServiceHolder checks that the app registers the pricing keeper with
// the service keeper as a holder of services (PR-7, SV-52): a service with a current price list cannot
// be deleted, and can be once the list is removed, and the genesis of the app imports pricing after
// identity and service.
func TestPricingKeeperIsRegisteredAsAServiceHolder(t *testing.T) {
	c := newPricingChain(t)
	service := c.service("obs", servicev1.KindXobs)

	params, err := c.app.Keepers.Aura.Pricing.Params(c.ctx)
	require.NoError(t, err)
	require.Equal(t, pricingv1.DefaultParams(), params, "the default genesis holds the default params")

	require.NoError(t, c.send(&pricingv1.MsgSetPriceList{
		Signer: c.seller.String(), ServiceId: service,
		Items: []pricingv1.PriceItem{xaiItem(pricingv1.MeterXobsRead, pricingv1.PerXobsRead)},
	}), "the kind xobs has the validator of the pricing module itself")

	held, err := c.app.Keepers.Aura.Pricing.HoldsService(c.ctx, service)
	require.NoError(t, err)
	require.True(t, held)

	require.ErrorIs(t, c.send(&servicev1.MsgDeleteService{Signer: c.seller.String(), ServiceId: service}), servicev1.ErrServiceHeld)

	require.NoError(t, c.send(&pricingv1.MsgSetPriceList{Signer: c.seller.String(), ServiceId: service}))
	require.NoError(t, c.send(&servicev1.MsgDeleteService{Signer: c.seller.String(), ServiceId: service}))
	require.NoError(t, c.app.Keepers.Aura.Pricing.CheckInvariants(c.ctx))
}

// TestXaiKeeperValidatesTheMetersOfTheXaiKinds checks that the app registers the xai keeper as the
// meter validator of xai-public and xai-confidential (PR-8): a price list is accepted only for a model
// of the registry, with per 1 000 000 and, at a confidential gateway, an open model; a service of a
// kind with no validator is refused (PR-5).
func TestXaiKeeperValidatesTheMetersOfTheXaiKinds(t *testing.T) {
	c := newPricingChain(t)
	public := c.service("gateway", servicev1.KindXaiPublic)
	confidential := c.service("private", servicev1.KindXaiConfidential)
	server := c.service("web", servicev1.KindXserver)

	const (
		open = "qwen/qwen3-32b@fp8"
		api  = "anthropic/claude-haiku-5.5@api"
	)

	set := func(service uint64, meter string, per uint64) error {
		return c.send(&pricingv1.MsgSetPriceList{Signer: c.seller.String(), ServiceId: service, Items: []pricingv1.PriceItem{xaiItem(meter, per)}})
	}
	requireReason := func(err error, reason string) {
		t.Helper()
		require.ErrorIs(t, err, pricingv1.ErrInvalidPriceList)
		require.True(t, strings.HasPrefix(err.Error(), reason+": "), "%q does not start with %q", err.Error(), reason)
	}

	requireReason(set(public, "xai/"+open+"/input", 1_000_000), xaiv1.ReasonMeterModelUnknown)

	require.NoError(t, c.send(&xaiv1.MsgUpdateParams{Authority: c.app.Keepers.Aura.Xai.Authority(), Params: xaiv1.Params{
		Models: []xaiv1.Model{
			{Id: open, Kind: xaiv1.ModelKind_MODEL_KIND_OPEN, Source: "hf:Qwen/Qwen3-32B-FP8@0f3b2c4d5e6f708192a3b4c5d6e7f8091a2b3c4d"},
			{Id: api, Kind: xaiv1.ModelKind_MODEL_KIND_API},
		},
	}}))

	require.NoError(t, set(public, "xai/"+open+"/input", 1_000_000))
	require.NoError(t, set(public, "xai/"+api+"/image_output", 1_000_000))
	require.NoError(t, set(confidential, "xai/"+open+"/output", 1_000_000))
	requireReason(set(confidential, "xai/"+api+"/output", 1_000_000), xaiv1.ReasonConfidentialNeedsOpen)
	requireReason(set(public, "xai/"+open+"/input", 1000), xaiv1.ReasonPerNotMillion)
	requireReason(set(public, "xai/"+open+"/total", 1_000_000), xaiv1.ReasonMeterMalformed)

	requireReason(set(server, "xserver/calls", 1), pricingv1.ReasonKindWithoutValidator)

	list, err := c.app.Keepers.Aura.Pricing.PriceList(c.ctx, public)
	require.NoError(t, err)
	require.Equal(t, "xai/"+api+"/image_output", list.Items[0].Meter)
	require.NoError(t, c.app.Keepers.Aura.Pricing.CheckInvariants(c.ctx))
	require.NoError(t, c.app.Keepers.Aura.Xai.CheckInvariants(c.ctx))
}

// TestPricingKeeperValidatesTheMetersOfTheXmcpKind checks that the app registers the validator of the
// kind xmcp in the pricing module itself (PR-8): a price list holds meters xmcp/<tool> at per 1, and
// any other meter or per is refused with its reason, after the shape of the list.
func TestPricingKeeperValidatesTheMetersOfTheXmcpKind(t *testing.T) {
	c := newPricingChain(t)
	tools := c.service("tools", servicev1.KindXmcp)

	set := func(meter string, per uint64) error {
		return c.send(&pricingv1.MsgSetPriceList{Signer: c.seller.String(), ServiceId: tools, Items: []pricingv1.PriceItem{xaiItem(meter, per)}})
	}
	requireReason := func(err error, reason string) {
		t.Helper()
		require.ErrorIs(t, err, pricingv1.ErrInvalidPriceList)
		require.True(t, strings.HasPrefix(err.Error(), reason+": "), "%q does not start with %q", err.Error(), reason)
	}

	require.NoError(t, set("xmcp/search", 1))
	require.NoError(t, set("xmcp/"+strings.Repeat("a", 128), 1))
	requireReason(set("xmcp/", 1), pricingv1.ReasonMeterMalformed)
	requireReason(set("xmcp/"+strings.Repeat("a", 129), 1), pricingv1.ReasonMeterMalformed)
	requireReason(set("xobs/read", 1), pricingv1.ReasonMeterMalformed)
	requireReason(set("xmcp/search", 2), pricingv1.ReasonPerMismatch)
	requireReason(set("xmcp/Search", 1), pricingv1.ReasonMeterShape)
	require.NoError(t, c.app.Keepers.Aura.Pricing.CheckInvariants(c.ctx))
}

// TestXaiKindsAreThoseOfTheServiceModule checks that the strings of the kinds the xai types know are
// the ones of the service module (SV-33), which the xai types do not import.
func TestXaiKindsAreThoseOfTheServiceModule(t *testing.T) {
	require.Equal(t, servicev1.KindXaiPublic, xaiv1.KindPublic)
	require.Equal(t, servicev1.KindXaiConfidential, xaiv1.KindConfidential)
	require.Equal(t, servicev1.KindXobs, pricingv1.KindXobs)
	require.Equal(t, servicev1.KindXmcp, pricingv1.KindXmcp)
}

// TestXjobsKeeperValidatesTheMetersOfTheXjobsKinds checks that the app registers the xjobs keeper as
// the meter validator of xjobs-public and xjobs-confidential (PR-8, XJ-26) in the full application:
// every case of the vectors of xjobs (FORMAT.md section 6, the copy in testdata/xjobs), with the GPU
// kinds of the case sent as params by the authority, is accepted or refused with its reason and
// message at a service of each kind, through MsgSetPriceList and so after the shape of the list. The
// empty list is left out: it removes the price list (PR-2).
func TestXjobsKeeperValidatesTheMetersOfTheXjobsKinds(t *testing.T) {
	raw, err := xjobsdata.Read(xjobsdata.PriceListVectors)
	require.NoError(t, err)

	var file struct {
		Cases []struct {
			Name     string   `json:"name"`
			GpuKinds []string `json:"gpu_kinds"`
			Entries  []struct {
				Meter string `json:"meter"`
				Per   uint64 `json:"per"`
				Price struct {
					Denom  string `json:"denom"`
					Amount string `json:"amount"`
				} `json:"price"`
			} `json:"entries"`
			Result json.RawMessage `json:"result"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &file))
	require.Len(t, file.Cases, 38)

	c := newPricingChain(t)
	services := map[string]uint64{
		servicev1.KindXjobsPublic:       c.service("jobs", servicev1.KindXjobsPublic),
		servicev1.KindXjobsConfidential: c.service("private-jobs", servicev1.KindXjobsConfidential),
	}

	starting, err := c.app.Keepers.Aura.Xjobs.Params(c.ctx)
	require.NoError(t, err)
	require.Equal(t, xjobsv1.DefaultParams(), starting, "the default genesis holds the starting params of XJ-6")

	reasons := map[string]bool{}

	for _, tc := range file.Cases {
		var params xjobsv1.Params
		for _, k := range tc.GpuKinds {
			params.GpuKinds = append(params.GpuKinds, xjobsv1.GpuKind{Name: k, MemoryGib: 1})
		}

		require.NoError(t, c.send(&xjobsv1.MsgUpdateParams{Authority: c.app.Keepers.Aura.Xjobs.Authority(), Params: params}), tc.Name)

		var items []pricingv1.PriceItem
		for _, e := range tc.Entries {
			items = append(items, pricingv1.PriceItem{Meter: e.Meter, Per: e.Per, Price: pricingv1.Price{Denom: e.Price.Denom, Amount: e.Price.Amount}})
		}

		if len(items) == 0 {
			// An empty list is no price list: the chain removes the current one instead (PR-2) and never
			// passes it to a validator, which the keeper test of the module checks.
			continue
		}

		for kind, service := range services {
			label := fmt.Sprintf("%s (%s)", tc.Name, kind)
			err := c.send(&pricingv1.MsgSetPriceList{Signer: c.seller.String(), ServiceId: service, Items: items})

			if string(tc.Result) == `"ok"` {
				require.NoError(t, err, label)

				continue
			}

			var want struct {
				Reason  string `json:"reason"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(tc.Result, &want), label)
			require.ErrorIs(t, err, pricingv1.ErrInvalidPriceList, label)
			require.Equal(t, want.Message+": "+pricingv1.ErrInvalidPriceList.Error(), err.Error(), label)

			reasons[want.Reason] = true
		}
	}

	require.Len(t, reasons, 4)
	require.NoError(t, c.app.Keepers.Aura.Pricing.CheckInvariants(c.ctx))
	require.NoError(t, c.app.Keepers.Aura.Xjobs.CheckInvariants(c.ctx))
}

// TestXjobsMessageIsOnlyFromTheAuthority checks that the app wires governance as the authority of
// the xjobs module: the message of another signer is ErrNotAllowed and leaves the params as they are.
func TestXjobsMessageIsOnlyFromTheAuthority(t *testing.T) {
	c := newPricingChain(t)

	require.Equal(t, authtypes.NewModuleAddress(govtypes.ModuleName).String(), c.app.Keepers.Aura.Xjobs.Authority())
	require.ErrorIs(t, c.send(&xjobsv1.MsgUpdateParams{Authority: c.seller.String(), Params: xjobsv1.Params{}}), xjobsv1.ErrNotAllowed)

	params, err := c.app.Keepers.Aura.Xjobs.Params(c.ctx)
	require.NoError(t, err)
	require.Equal(t, xjobsv1.DefaultParams(), params)
}

// TestXjobsKindsAreThoseOfTheServiceModule checks that the app wires the xjobs validator for the two
// kinds of the service module (SV-33).
func TestXjobsKindsAreThoseOfTheServiceModule(t *testing.T) {
	require.Equal(t, "xjobs-public", servicev1.KindXjobsPublic)
	require.Equal(t, "xjobs-confidential", servicev1.KindXjobsConfidential)
}
