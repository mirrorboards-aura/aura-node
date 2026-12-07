package v2_4_0

import (
	utypes "github.com/mirrorboards-aura/aura-node/upgrades/types"
)

func init() {
	utypes.RegisterUpgrade(UpgradeName, NewUpgrade)
}
