package links

import (
	"math"
	"time"
)

// What the index asks of the clock of the host, and of the people who read what it holds, is these two times. Neither is a timer: nothing in the index waits for either to pass. A
// time is read when a person asks or reads, and compared with the time a list ended.
const (
	// MaxAge is how old the last list of a type that is polled may be before a read of a person finds it stale, and has the host list it again once. It is five minutes: a person who
	// reads sees the links the index holds, with the time they are as of, and the list that this read asks for follows through the change that it makes when it lands.
	MaxAge = 5 * time.Minute
	// RefreshInterval is the shortest time between two lists of a connection that a person's refresh, or a read that finds a type stale, asks for. A request that comes sooner is
	// refused, and told when it may come again.
	RefreshInterval = 30 * time.Second
)

// Limits bound what the index holds, in resources (the entries of the index: a resource that bears keys is one) and in bytes, for each connection and for all of them together. A
// resource that does not fit is left out and counted in the state of its type, and room that is made by what ends is used by the next resource that arrives. The bytes are the index's
// own account of what it holds (see the costs below), which the benchmark of the index compares with the memory of the process.
type Limits struct {
	// ConnectionResources and ConnectionBytes bound one connection.
	ConnectionResources int
	ConnectionBytes     int64
	// TotalResources and TotalBytes bound every connection together. The bound is read before a resource is added, so that connections that are fed at once may pass it by what one
	// resource holds each, and no more.
	TotalResources int
	TotalBytes     int64
}

// The limits of the host's index. 48 MiB is the budget of the index at the Large estate (docs/graph/budgets.md), and a connection may hold two thirds of it, so that one connection that
// lists a great deal leaves room for the others.
const (
	defaultConnectionResources = 250_000
	defaultConnectionBytes     = 32 << 20
	defaultTotalResources      = 300_000
	defaultTotalBytes          = 48 << 20
)

// DefaultLimits returns the limits of the host's index.
func DefaultLimits() Limits {
	return Limits{
		ConnectionResources: defaultConnectionResources, ConnectionBytes: defaultConnectionBytes,
		TotalResources: defaultTotalResources, TotalBytes: defaultTotalBytes,
	}
}

// What each thing the index holds is accounted at, in bytes. They are the sizes of the records and of the entries of the maps that find them, with what a map costs for the room it keeps
// to grow, rounded as the allocator rounds, and a text at its length and the record that names it. They are not measured on each call: BenchmarkLinksIndex reports what the process holds
// for what the index says it holds, and a test keeps them from drifting below the size of the records.
const (
	// costUnit is a unit and its entry in the cell's map, besides the bytes of its name.
	costUnit = 160
	// costResource is the record of a resource, with its entry in the map that finds it by name and its place in the list of its unit. The name is added at its length.
	costResource = 144
	// costKey is the entry of a resource for one of its keys and the entry of the value for the resource.
	costKey = 24
	// costValue is a value that something holds a key of: its digest, its kind, and its entry in the map that finds it by digest.
	costValue = 96
	// costText is what a text of the table costs besides its bytes.
	costText = 64
)

// ref narrows an index or a count of the tables of a connection to the number that names it there. The tables of a connection hold at most what its limits allow, which is far below the
// largest number, so the saturating is a bound that is never reached and not a case that is handled.
func ref(n int) uint32 {
	return uint32(min(max(n, 0), math.MaxUint32))
}
