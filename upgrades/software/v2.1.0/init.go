// Package v2_1_0
// nolint revive
package v2_1_0

import (
	dv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/deployment/v1"
	mv1 "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
	otypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/oracle/v2"

	utypes "github.com/mirrorboards-aura/aura-node/upgrades/types"
)

func init() {
	utypes.RegisterUpgrade(UpgradeName, initUpgrade)

	utypes.RegisterMigration(otypes.ModuleName, 1, newOracleMigration)
	utypes.RegisterMigration(dv1.ModuleName, 7, newDeploymentMigration)
	utypes.RegisterMigration(mv1.ModuleName, 8, newMarketMigration)
}
