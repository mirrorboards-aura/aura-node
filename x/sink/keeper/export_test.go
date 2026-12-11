package keeper

import "context"

// initialized reports whether genesis has stored the params.
func (k *keeper) initialized(ctx context.Context) (bool, error) {
	return k.params.Has(ctx)
}
