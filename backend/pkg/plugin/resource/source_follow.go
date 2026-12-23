package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// sourceFollow is a type the host follows on its own behalf on a connection.
type sourceFollow struct {
	pluginID, connection string
	// typ is the type, and target what is read of it: its route, provider and authority are filled in from the connection.
	typ    string
	target resourcev2.ReadTarget
	// revision is the revision of the catalog that the follow was planned from.
	revision string
	// updates says whether the session follows its source or lists it once.
	updates string
}

// followCatalogError is why the catalog of the route could not be read for a follow, which is of the connection and not
// of the type.
type followCatalogError struct{ err error }

func (e *followCatalogError) Error() string { return e.err.Error() }
func (e *followCatalogError) Unwrap() error { return e.err }

// followSource opens the host's interest in the session of a type: it reads the route's catalog and the authority of the
// type, has the host admit the open, and returns an interest that reads the session, with the catalog it was opened from.
// The caller releases the interest. A catalog that is not the planned one is errIngestCatalogChanged. No page waits for
// what the host follows, so the interest and what is read through it count in the background allowance.
func (c *controller) followSource(ctx context.Context, follow sourceFollow) (*sourceInterest, resourcev2.Catalog, error) {
	var none resourcev2.Catalog
	pluginID := follow.pluginID
	route := resourcev2.AccessRoute{Connection: follow.connection}
	_, _, work, cleanup, err := c.operationGeneration(invocation.HostContext(ctx), pluginID, route)
	if err != nil {
		return nil, none, err
	}
	defer cleanup()
	admission, catalog, err := c.routeCatalog(work, pluginID, route)
	if err != nil {
		return nil, none, &followCatalogError{err: err}
	}
	if catalog.Revision != follow.revision {
		return nil, none, errIngestCatalogChanged
	}
	authority, err := c.resolveAuthority(work, pluginID, route, catalog, admission, follow.typ)
	if err != nil {
		return nil, none, err
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return nil, none, err
	}
	target := follow.target
	target.Route, target.Provider, target.Authority = route, catalog.Provider, authority.Authority
	observed := WithObservation(work, Observation{admission: admission.catalogAdmission, plugin: pluginID, route: route, digest: sha256.Sum256(encoded), discovery: nil})
	admitted, err := c.admit(observed, viewdata.OperationOpen, readTarget(pluginID, target))
	if err != nil {
		return nil, none, err
	}
	// The host's own readers consume facts, not styles. A viewer sharing this session supplies its own visual demand.
	admitted = context.WithValue(admitted, skipVisualDemandKey{}, true)
	interest, err := c.sources.acquire(admitted, pluginID, target, follow.updates)
	if err != nil {
		return nil, none, err
	}
	if err = c.sources.attachReadInterest(interest); err != nil {
		c.sources.releaseInterest(interest)
		return nil, none, err
	}
	return interest, catalog, nil
}
