# Feegrant

A patched copy of the `keeper`, `module` and `simulation` packages of `cosmossdk.io/x/feegrant` v0.2.0 (Apache License 2.0, see `LICENSE`). The types package `cosmossdk.io/x/feegrant` (messages, allowances, keys, protobuf registration) stays an upstream dependency, so no protobuf type is registered twice. The node wires the keeper and the module from here (`app/types/app.go`, `app/modules.go`, `app/config.go`); the ante `DeductFeeDecorator` receives this keeper.

Every copied file starts with a provenance comment.

## Changes against upstream

- KB-10 (`keeper/keeper.go`, `revokeAllowance`): the expiry queue entry is deleted under `FeeAllowanceKey(granter, grantee)[1:]`. Upstream used the swapped pair `FeeAllowanceKey(grantee, granter)[1:]`, so a revoked or exhausted grant (`UseGrantedFees`) left its queue entry, and `RemoveExpiredAllowances` at the old expiry deleted a newer grant of the same pair. Owner decision D-1; see `KNOWN_BUGS.md` KB-10 in `aura-research`. Tests: `keeper/kb10_test.go`.
- `keeper/grpc_query.go`: `status.Errorf(codes.Internal, err.Error())` became `status.Error(...)`, because the Go `printf` vet check that `go test` runs rejects the non-constant format string. No behaviour change.
- `keeper/migrations.go` (`Migrate1to2`) and its `RegisterMigration` call in `module/module.go` are removed, and `ConsensusVersion` is 1 instead of 2: this chain starts from its own genesis and never upgrades from an upstream version, so the migration cannot run.
- Import paths of the copied packages point at this copy.

The upstream tests of the three packages are kept and pass.
