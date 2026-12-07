package query

import (
	mtypes "github.com/mirrorboards-aura/aura-chain-sdk/go/node/market/v1"
)

// Client interface
type Client interface {
	Orders(filters OrderFilters) (Orders, error)
	Order(id mtypes.OrderID) (Order, error)
	Bids(filters BidFilters) (Bids, error)
	Bid(id mtypes.BidID) (Bid, error)
	Leases(filters LeaseFilters) (Leases, error)
	Lease(id mtypes.LeaseID) (Lease, error)
}
