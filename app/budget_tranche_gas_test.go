package app_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	storetypes "cosmossdk.io/store/types"
	"cosmossdk.io/x/feegrant"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/stretchr/testify/require"

	budgetv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/budget/v1"
)

// The gas of the transactions of tranches (BU-15, BU-17, BU-18, BU-21), measured on the whole app: a transaction
// signed with one secp256k1 key in SIGN_MODE_DIRECT goes to BaseApp.SimDeliver, the runTx of DeliverTx, and
// the test reads GasUsed. Every measurement runs on a fresh app, since a delivered transaction changes the
// state. The test prints the table and fails when the gas of a row reaches its limit; the limit is the
// heaviest measured gas times 1.5, rounded up to full 10 000 (BU-47).

const (
	gasTrancheAmount = 1_000_000
	gasFee           = 10
	gasLimitOfTx     = 10_000_000
)

// gasShape is the state of the path that a measurement runs in.
type gasShape struct {
	name     string
	depth    int  // budgets on the path of the subject, 1 to 4 (BU-11)
	gateways int  // gateways on the attachment, 1 to 16 (BU-13)
	rules    int  // own rules of the root, so counters per budget, 1 to 4 (BU-8, BU-10)
	fullFeeG bool // the feegrant has a spend limit and an expiry, so each use writes it
}

var (
	gasLight = gasShape{name: "light", depth: 1, gateways: 1, rules: 1}
	gasHeavy = gasShape{name: "heavy", depth: 4, gateways: 16, rules: 4, fullFeeG: true}
)

// gasRig is an app with a provider that owns a gateway, a service key with authz grants of the provider,
// a payer that grants fees, and the organization acme whose subject has the path of the shape.
type gasRig struct {
	c        *spendChain
	shape    gasShape
	provider organization
	gateway  uint64
	subject  budgetv1.Subject
	service  cryptotypes.PrivKey
	payer    cryptotypes.PrivKey
	blockAt  time.Time
}

// newGasRig builds the rig. When open is true the pair of the gateway and the subject has a tranche of
// gasTrancheAmount; when expiring is true that tranche expires at the time of the block of the measurement.
func newGasRig(t *testing.T, shape gasShape, open, expiring bool) *gasRig {
	t.Helper()

	c := newSpendChain(t)
	r := &gasRig{c: c, shape: shape, service: c.grantee, payer: newKey("payer"), blockAt: time.Unix(1_800_000_000, 0).UTC()}

	r.provider = c.organization("provider-corp")
	r.gateway = c.service(r.provider, "gateway")
	agent := c.service(c.acme, "agent")
	r.subject = serviceSubject(agent)

	// The path: a root with `rules` own rules, and shape.depth-1 descendants that take the whole share, so
	// every budget of the path has `rules` counters.
	signer := c.acme.addr.String()
	all := []budgetv1.Rule{
		{Kind: budgetv1.RuleKind_RULE_KIND_TOTAL, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_DAY, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_WEEK, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
		{Kind: budgetv1.RuleKind_RULE_KIND_RECURRING, Period: budgetv1.Period_PERIOD_MONTH, Amount: sdk.NewInt64Coin(settlement, 1_000_000_000_000)},
	}

	c.mustHandle(&budgetv1.MsgSetBudget{Signer: signer, Rules: all[:shape.rules], Gateways: []uint64{r.gateway}})

	for i := 1; i < shape.depth; i++ {
		c.mustHandle(&budgetv1.MsgCreateBudget{Signer: signer, ParentId: uint64(i), Share: 100})
	}

	gateways := make([]uint64, 0, shape.gateways)
	for i := 0; i < shape.gateways-1; i++ {
		gateways = append(gateways, 1000+uint64(i))
	}

	c.mustHandle(&budgetv1.MsgAttach{Signer: signer, Subject: r.subject, BudgetId: uint64(shape.depth), Gateways: append(gateways, r.gateway)})

	// The grants: the service key acts for the active key of the provider on the two messages of tranches.
	for _, msg := range []sdk.Msg{&budgetv1.MsgDrawBudget{}, &budgetv1.MsgSettleTranche{}} {
		require.NoError(t, c.app.Keepers.Cosmos.Authz.SaveGrant(c.ctx(), r.serviceAddr(), r.provider.addr, authz.NewGenericAuthorization(sdk.MsgTypeURL(msg)), nil))
	}

	// The fee: the payer grants fees to the service key and to the active key of the provider, for the
	// messages that each of them signs.
	require.NoError(t, fund(c.ctx(), c.app, sdk.AccAddress(r.payer.PubKey().Address()), uact(1_000_000)))
	require.NoError(t, fund(c.ctx(), c.app, r.provider.addr, uact(1_000)))

	allowed := []string{sdk.MsgTypeURL(&authz.MsgExec{}), sdk.MsgTypeURL(&budgetv1.MsgDrawBudget{}), sdk.MsgTypeURL(&budgetv1.MsgSettleTranche{})}

	for _, grantee := range []sdk.AccAddress{r.serviceAddr(), r.provider.addr} {
		basic := &feegrant.BasicAllowance{}

		if shape.fullFeeG {
			expires := r.blockAt.Add(24 * time.Hour)
			basic = &feegrant.BasicAllowance{SpendLimit: uact(1_000_000), Expiration: &expires}
		}

		allowance, err := feegrant.NewAllowedMsgAllowance(basic, allowed)
		require.NoError(t, err)
		require.NoError(t, c.app.Keepers.Cosmos.FeeGrant.GrantAllowance(c.ctx(), r.payerAddr(), grantee, allowance))
	}

	if open {
		at := r.blockAt
		if expiring {
			at = at.Add(-time.Hour) // the tranche lives one hour, so it ends at the time of the block
		}

		msg := r.draw()
		handler := c.app.MsgServiceRouter().Handler(msg)
		_, err := handler(c.ctx().WithBlockTime(at), msg)
		require.NoError(t, err)
	}

	return r
}

func (r *gasRig) serviceAddr() sdk.AccAddress { return sdk.AccAddress(r.service.PubKey().Address()) }
func (r *gasRig) payerAddr() sdk.AccAddress   { return sdk.AccAddress(r.payer.PubKey().Address()) }

func (r *gasRig) draw() *budgetv1.MsgDrawBudget {
	return &budgetv1.MsgDrawBudget{Signer: r.provider.addr.String(), Gateway: r.gateway, Subject: r.subject, Amount: sdk.NewInt64Coin(settlement, gasTrancheAmount)}
}

// settle is the settlement of the tranche 1 with the amount spent.
func (r *gasRig) settle(spent int64) *budgetv1.MsgSettleTranche {
	return &budgetv1.MsgSettleTranche{Signer: r.provider.addr.String(), TrancheId: 1, Spent: sdk.NewInt64Coin(settlement, spent)}
}

// exec is MsgExec of the service key.
func (r *gasRig) exec(msgs ...sdk.Msg) sdk.Msg { return r.c.exec(msgs...) }

// messageGas is the gas of the handlers of msgs in a row, on a copy of the state that is thrown away: the
// gas of the messages alone, without the transaction, the signature, the fee and MsgExec.
func (r *gasRig) messageGas(t *testing.T, msgs ...sdk.Msg) uint64 {
	t.Helper()

	ctx, _ := r.c.ctx().CacheContext()
	ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())

	for _, msg := range msgs {
		handler := r.c.app.MsgServiceRouter().Handler(msg)
		require.NotNil(t, handler)

		_, err := handler(ctx, msg)
		require.NoError(t, err)
	}

	return ctx.GasMeter().GasConsumed()
}

// gasUsed signs msgs with key, with fee granter granter when it is not nil, delivers the transaction and
// returns its GasUsed together with the error of the delivery.
func (r *gasRig) gasUsed(t *testing.T, key cryptotypes.PrivKey, granter sdk.AccAddress, msgs ...sdk.Msg) (uint64, error) {
	t.Helper()

	info, _, err := r.c.app.SimDeliver(r.c.app.TxConfig().TxEncoder(), r.c.buildTx(t, key, granter, uact(gasFee), true, msgs...))

	return info.GasUsed, err
}

// buildTx is the transaction of msgs of key in SIGN_MODE_DIRECT with fee, paid by granter when it is not nil
// and by the signer otherwise, at the account number and sequence of the key in the state of c.ctx(). When
// signed is true the key signs it; otherwise the signature is empty, as a client builds a transaction it only
// simulates.
func (c *spendChain) buildTx(t *testing.T, key cryptotypes.PrivKey, granter sdk.AccAddress, fee sdk.Coins, signed bool, msgs ...sdk.Msg) sdk.Tx {
	t.Helper()

	cfg := c.app.TxConfig()
	addr := sdk.AccAddress(key.PubKey().Address())
	account := c.app.Keepers.Cosmos.Acct.GetAccount(c.ctx(), addr)
	require.NotNil(t, account)

	builder := cfg.NewTxBuilder()
	require.NoError(t, builder.SetMsgs(msgs...))
	builder.SetGasLimit(gasLimitOfTx)
	builder.SetFeeAmount(fee)

	if granter != nil {
		builder.SetFeeGranter(granter)
	}

	sign := func(sig signing.SignatureV2) { require.NoError(t, builder.SetSignatures(sig)) }

	// The first pass sets the public key and the mode, the second signs the bytes of the transaction.
	sign(signing.SignatureV2{PubKey: key.PubKey(), Data: &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT}, Sequence: account.GetSequence()})

	if signed {
		data := authsigning.SignerData{Address: addr.String(), ChainID: c.app.ChainID(), AccountNumber: account.GetAccountNumber(), Sequence: account.GetSequence(), PubKey: key.PubKey()}
		sig, err := clienttx.SignWithPrivKey(t.Context(), signing.SignMode_SIGN_MODE_DIRECT, data, builder, key, cfg, account.GetSequence())
		require.NoError(t, err)
		sign(sig)
	}

	return builder.GetTx()
}

// gasCase is one transaction of the table.
type gasCase struct {
	row      string
	open     bool // the pair has an open tranche
	expiring bool // and that tranche ends at the time of the block
	fails    error
	// build returns the signer, the fee granter (nil: the signer pays) and the messages.
	build func(r *gasRig) (cryptotypes.PrivKey, sdk.AccAddress, []sdk.Msg)
	// messages are the messages whose handlers are measured alone, for the split of the gas; nil for none.
	messages func(r *gasRig) []sdk.Msg
}

const gasRefund, gasOverrun = 400_000, 1_050_000

func viaExec(msgs func(r *gasRig) []sdk.Msg) func(r *gasRig) (cryptotypes.PrivKey, sdk.AccAddress, []sdk.Msg) {
	return func(r *gasRig) (cryptotypes.PrivKey, sdk.AccAddress, []sdk.Msg) {
		return r.service, r.payerAddr(), []sdk.Msg{r.exec(msgs(r)...)}
	}
}

func direct(feeGrant bool, msgs func(r *gasRig) []sdk.Msg) func(r *gasRig) (cryptotypes.PrivKey, sdk.AccAddress, []sdk.Msg) {
	return func(r *gasRig) (cryptotypes.PrivKey, sdk.AccAddress, []sdk.Msg) {
		var granter sdk.AccAddress
		if feeGrant {
			granter = r.payerAddr()
		}

		return r.provider.key, granter, msgs(r)
	}
}

func drawOnly(r *gasRig) []sdk.Msg    { return []sdk.Msg{r.draw()} }
func refundOnly(r *gasRig) []sdk.Msg  { return []sdk.Msg{r.settle(gasRefund)} }
func overrunOnly(r *gasRig) []sdk.Msg { return []sdk.Msg{r.settle(gasOverrun)} }
func renewRefund(r *gasRig) []sdk.Msg {
	return []sdk.Msg{r.settle(gasRefund), r.draw()}
}
func renewOverrun(r *gasRig) []sdk.Msg {
	return []sdk.Msg{r.settle(gasOverrun), r.draw()}
}

// gasCases are the rows of the table; a row with several cases is the heaviest of them.
func gasCases() []gasCase {
	return []gasCase{
		{row: "E  Exec{}, no inner message (fails in the handler), fee_granter", fails: sdkerrors.ErrInvalidRequest, build: viaExec(func(*gasRig) []sdk.Msg { return nil })},
		{row: "A  Exec{Draw}", build: viaExec(drawOnly), messages: drawOnly},
		{row: "A2 Exec{Draw}, old tranche of the pair expired in this block", open: true, expiring: true, build: viaExec(drawOnly), messages: drawOnly},
		{row: "B1 Exec{Settle}, refund", open: true, build: viaExec(refundOnly), messages: refundOnly},
		{row: "B2 Exec{Settle}, overrun", open: true, build: viaExec(overrunOnly), messages: overrunOnly},
		{row: "B3 Exec{Settle}, tranche expired in this block (fails)", open: true, expiring: true, fails: budgetv1.ErrTrancheNotFound, build: viaExec(refundOnly)},
		{row: "C  Exec{Settle, Draw}, renewal (heavier of refund and overrun)", open: true, build: viaExec(renewRefund), messages: renewRefund},
		{row: "C  Exec{Settle, Draw}, renewal (heavier of refund and overrun)", open: true, build: viaExec(renewOverrun), messages: renewOverrun},
		{row: "D1 Draw direct, fee paid by the signer", build: direct(false, drawOnly), messages: drawOnly},
		{row: "D2 Draw direct, fee_granter", build: direct(true, drawOnly), messages: drawOnly},
		{row: "D3 Settle direct (refund), fee paid by the signer", open: true, build: direct(false, refundOnly), messages: refundOnly},
		{row: "D4 Settle direct (refund), fee_granter", open: true, build: direct(true, refundOnly), messages: refundOnly},
		{row: "D5 Settle direct (overrun), fee_granter", open: true, build: direct(true, overrunOnly), messages: overrunOnly},
	}
}

// gasLimits are the limits of the rows, from the heaviest measured gas: 1.5 times, rounded up to full 10 000
// (BU-47). A row without a limit fails the test, so a new row needs its limit.
var gasLimits = map[string]uint64{
	"E  Exec{}, no inner message (fails in the handler), fee_granter": 120_000,
	"A  Exec{Draw}": 230_000,
	"A2 Exec{Draw}, old tranche of the pair expired in this block":   250_000,
	"B1 Exec{Settle}, refund":                                        190_000,
	"B2 Exec{Settle}, overrun":                                       190_000,
	"B3 Exec{Settle}, tranche expired in this block (fails)":         130_000,
	"C  Exec{Settle, Draw}, renewal (heavier of refund and overrun)": 310_000,
	"D1 Draw direct, fee paid by the signer":                         200_000,
	"D2 Draw direct, fee_granter":                                    230_000,
	"D3 Settle direct (refund), fee paid by the signer":              160_000,
	"D4 Settle direct (refund), fee_granter":                         190_000,
	"D5 Settle direct (overrun), fee_granter":                        190_000,
}

func gasLimitOf(heaviest uint64) uint64 {
	return uint64(math.Ceil(float64(heaviest)*1.5/10_000)) * 10_000
}

// measured is the gas of a row in a shape.
type measured struct{ tx, msg uint64 }

func TestBudgetTrancheGas_Table(t *testing.T) {
	results := map[string]map[string]measured{}

	var order []string

	for _, tc := range gasCases() {
		if results[tc.row] == nil {
			results[tc.row] = map[string]measured{}
			order = append(order, tc.row)
		}

		for _, shape := range []gasShape{gasLight, gasHeavy} {
			r := newGasRig(t, shape, tc.open, tc.expiring)

			var msgGas uint64
			if tc.messages != nil {
				msgGas = r.messageGas(t, tc.messages(r)...)
			}

			key, granter, msgs := tc.build(r)
			gas, err := r.gasUsed(t, key, granter, msgs...)

			if tc.fails != nil {
				require.ErrorIs(t, err, tc.fails, tc.row)
			} else {
				require.NoError(t, err, "%s, %s", tc.row, shape.name)
			}

			require.NotZero(t, gas, tc.row)

			if old := results[tc.row][shape.name]; gas > old.tx {
				results[tc.row][shape.name] = measured{tx: gas, msg: msgGas}
			}
		}
	}

	var table strings.Builder

	fmt.Fprintf(&table, "\n%-62s %9s %9s %9s %9s %9s\n", "case", "light", "heavy", "limit", "msg light", "msg heavy")

	for _, row := range order {
		light, heavy := results[row]["light"], results[row]["heavy"]
		limit := gasLimitOf(max(light.tx, heavy.tx))

		fmt.Fprintf(&table, "%-62s %9d %9d %9d %9d %9d\n", row, light.tx, heavy.tx, limit, light.msg, heavy.msg)
	}

	table.WriteString(gasSplit(results))
	t.Log(table.String())

	for _, row := range order {
		limit, ok := gasLimits[row]
		require.True(t, ok, "row %q has no limit; the heaviest measured would give %d", row, gasLimitOf(max(results[row]["light"].tx, results[row]["heavy"].tx)))

		for shape, m := range results[row] {
			require.Less(t, m.tx, limit, "row %q, shape %s: the gas reached the limit of BU-47", row, shape)
		}
	}
}

// gasSplit prints the split of the gas of a transaction into the base (signature, size, fee, sequence, the
// walk of the ante), the feegrant, MsgExec and the messages, and the check of the renewal against the sum.
func gasSplit(results map[string]map[string]measured) string {
	var out strings.Builder

	out.WriteString("\nsplit (gas):\n")

	for _, shape := range []string{"light", "heavy"} {
		e := results["E  Exec{}, no inner message (fails in the handler), fee_granter"][shape]
		d1, d2 := results["D1 Draw direct, fee paid by the signer"][shape], results["D2 Draw direct, fee_granter"][shape]
		a := results["A  Exec{Draw}"][shape]
		b1 := results["B1 Exec{Settle}, refund"][shape]
		d3 := results["D3 Settle direct (refund), fee paid by the signer"][shape]
		c := results["C  Exec{Settle, Draw}, renewal (heavier of refund and overrun)"][shape]

		base := d1.tx - d1.msg                       // the transaction with one message, minus the message
		feegrant := d2.tx - d1.tx                    // the fee_granter against the signer paying
		execFixed := a.tx - d2.tx                    // MsgExec and the service key against the direct signature, both with fee_granter
		baseSettle := d3.tx - d3.msg                 // the same base measured on Settle
		predicted := (a.tx - a.msg) + a.msg + b1.msg // the base of Exec{Draw}, the draw and the settle

		fmt.Fprintf(&out, "%s: base(signature, size, ante) %d (from Settle %d); feegrant %d (+%d%% of the base); MsgExec + service key %d; draw %d; settle %d\n",
			shape, base, baseSettle, feegrant, 100*feegrant/max(base, 1), execFixed, a.msg, b1.msg)
		fmt.Fprintf(&out, "%s: Exec{} with no message (base + feegrant + MsgExec) %d\n", shape, e.tx)
		fmt.Fprintf(&out, "%s: renewal measured %d, predicted base+exec+draw+settle %d, deviation %.1f%%\n",
			shape, c.tx, predicted, 100*(float64(c.tx)-float64(predicted))/float64(predicted))
	}

	return out.String()
}
