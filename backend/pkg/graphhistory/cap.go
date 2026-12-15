package graphhistory

import "fmt"

// CapRequest sets, or removes, the size cap of one environment. See [Maintenance.SetCap].
type CapRequest struct {
	// Environment is the history to cap: the handle that [Sink.EnsureEnvironment] returned for it.
	Environment Environment `json:"environment"`
	// Bytes is the most that the history of the environment may hold, by the measure of [EnvironmentUsage.UsedBytes]. Zero removes the cap. It is
	// never negative.
	Bytes int64 `json:"bytes"`
}

// Validate refuses a request that no implementation can serve: an environment that is empty or not valid text, or a negative size.
func (r CapRequest) Validate() error {
	if r.Environment == "" || !ValidText(string(r.Environment)) {
		return fmt.Errorf("%w: a cap is set for the environment that holds the history", ErrInvalid)
	}
	if r.Bytes < 0 {
		return fmt.Errorf("%w: a cap is a number of bytes, or zero for none", ErrInvalid)
	}
	return nil
}

// EnvironmentUsage is how much one environment holds, against the cap that was set for it. [Info.Environments] lists it for every environment
// that holds history or has a cap.
type EnvironmentUsage struct {
	Environment Environment `json:"environment"`
	// UsedBytes is the size of what the history holds of the environment: its versions and their details, its relationships, its keys and
	// the identities of its resources, by the implementation's own measure. It is a measure of the history and not of a file: it falls when
	// history expires, it counts nothing that the next writes reuse as free, and it is the figure the cap bounds. An environment that records more
	// holds more. It leaves out the coverage of populations, which expiry keeps, and the action runs of the environment, which have a journal of their
	// own that the age of a run expires.
	UsedBytes int64 `json:"usedBytes"`
	// CapBytes is the cap that was set for the environment, and zero when it has none.
	CapBytes int64 `json:"capBytes"`
	// OverCap is true when the environment has a cap and holds more than it, and the history has nothing left to expire to bring it under: what is
	// left is live state, which the cap never deletes. It is false while an expiry for the cap is still under way, when UsedBytes is above CapBytes for
	// the moment, and false for an environment with no cap.
	OverCap bool `json:"overCap"`
}
