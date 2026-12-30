package graphquery

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The operations of the hub: the names a read goes by in the host's traces and in what it admits.
const (
	OperationInfo          = "graphquery.Info"
	OperationHistory       = "graphquery.History"
	OperationActionRuns    = "graphquery.ActionRuns"
	OperationNeighbourhood = "graphquery.Neighbourhood"
	OperationFind          = "graphquery.Find"
	OperationPath          = "graphquery.Path"
	OperationExplain       = "graphquery.Explain"
	OperationDiff          = "graphquery.Diff"
	OperationChanges       = "graphquery.Changes"
	OperationCoverage      = "graphquery.Coverage"
	OperationStatement     = "graphquery.Statement"
	OperationCatalog       = "graphquery.Catalog"
	OperationLinked        = "graphquery.Linked"
	OperationDependents    = "graphquery.Dependents"
	OperationWatch         = "graphquery.Watch"
)

// TargetKind is what a call must name.
type TargetKind int

// The kinds of target a call takes.
const (
	// TargetOptional is a call that may name a connection and may name none, and names no resource.
	TargetOptional TargetKind = iota
	// TargetConnection is a call about one connection.
	TargetConnection
	// TargetResource is a call about one resource.
	TargetResource
	// TargetEither is a call about one resource or one connection.
	TargetEither
)

// Invalid is a refusal of a request that never reached the boundary, so it has no request ID: it is the host's error all the same.
func Invalid(sentence string) error {
	return apperror.ForResource(resourcev2.NewError("INVALID_REQUEST", sentence), "")
}

// ValidText reports whether text is one the history can keep: valid UTF-8, without a NUL byte and not too long.
func ValidText(text string) bool {
	return len(text) <= MaxText && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

// ValidateTarget checks what a call names before the host is asked about it. A resource is checked in full by the admission that follows.
func ValidateTarget(target Target, kind TargetKind) error {
	if !ValidText(target.PluginID) || !ValidText(target.Route.Connection) {
		return Invalid(fmt.Sprintf("The plugin and the connection must be valid text of at most %d bytes.", MaxText))
	}
	named := target.PluginID != "" || target.Route.Connection != ""
	if named && (target.PluginID == "" || target.Route.Connection == "") {
		return Invalid("Name a plugin and a connection together, or neither.")
	}
	switch kind {
	case TargetOptional:
		if target.Reference != nil {
			return Invalid("This call is about connections, not about one resource.")
		}
	case TargetConnection:
		if !named || target.Reference != nil {
			return Invalid("This call is about one connection: name a plugin and a connection, and no resource.")
		}
	case TargetResource:
		if !named || target.Reference == nil {
			return Invalid("This call is about one resource: name a plugin, a connection and a resource.")
		}
	case TargetEither:
		if !named {
			return Invalid("Name a plugin and a connection, and optionally a resource.")
		}
	}
	return nil
}

// validateWindow checks the two ends of a window: canonical instants, the start before the end.
func validateWindow(from, to Instant) error {
	start, err := graphhistory.Instant(from).Micros()
	if err != nil {
		return Invalid("A window starts at an instant in microseconds since the epoch.")
	}
	end, err := graphhistory.Instant(to).Micros()
	if err != nil {
		return Invalid("A window ends at an instant in microseconds since the epoch.")
	}
	if start != 0 && end != 0 && start >= end {
		return Invalid("A window must start before it ends.")
	}
	return nil
}

// validatePage checks the size of a page and its cursor against the bounds of the history.
func validatePage(limit, maximum int, cursor string) error {
	if limit < 0 || limit > maximum {
		return Invalid("The page size is over the limit of the call.")
	}
	if len(cursor) > MaxCursorBytes || !utf8.ValidString(cursor) {
		return Invalid("The cursor is not one this call gave.")
	}
	return nil
}

func validateInstant(at Instant) error {
	if _, err := graphhistory.Instant(at).Micros(); err != nil {
		return Invalid("An instant is microseconds since the epoch.")
	}
	return nil
}

// validateWalk checks how far a call follows the edges around a resource, and along which relationships.
func validateWalk(up, down int, relationships []string) error {
	if up < 0 || up > MaxNeighbourhoodDepth || down < 0 || down > MaxNeighbourhoodDepth {
		return Invalid(fmt.Sprintf("Depth must be between zero and %d.", MaxNeighbourhoodDepth))
	}
	if len(relationships) > MaxRelationshipFilters {
		return Invalid(fmt.Sprintf("A neighbourhood is limited to at most %d relationships.", MaxRelationshipFilters))
	}
	for _, relationship := range relationships {
		if relationship == "" || !ValidText(relationship) {
			return Invalid(fmt.Sprintf("A relationship is valid text of at most %d bytes.", MaxText))
		}
	}
	return nil
}

// unitsOf names the units of a request in the history's terms: the scope entries of each become its scope key, which must be the canonical one, so that a unit is
// the same text whoever wrote it.
func unitsOf(units []Unit) ([]graphhistory.Unit, error) {
	if len(units) > MaxCoverageUnits {
		return nil, Invalid(fmt.Sprintf("A coverage request names at most %d units.", MaxCoverageUnits))
	}
	named := make([]graphhistory.Unit, len(units))
	for i, unit := range units {
		key := access.ScopeKey(unit.Scope)
		if _, err := graphhistory.ParseScopeKey(key); err != nil {
			return nil, Invalid("A scope names each dimension once, with a dimension that is not empty.")
		}
		named[i] = graphhistory.Unit{Type: unit.Type, Scope: key}
	}
	if err := graphhistory.ValidateUnits(named); err != nil {
		return nil, Invalid(fmt.Sprintf("A unit is a type, and a scope, of valid text of at most %d bytes.", MaxText))
	}
	return named, nil
}

// validateStatement checks the text and the parameters of a statement, and the rows it asks for.
func validateStatement(request StatementRequest) error {
	if request.Text == "" || len(request.Text) > MaxStatementBytes || !utf8.ValidString(request.Text) || strings.ContainsRune(request.Text, 0) {
		const kibibyte = 1 << 10
		return Invalid(fmt.Sprintf("A statement is text of at most %d KiB.", MaxStatementBytes/kibibyte))
	}
	if err := validateInstant(request.At); err != nil {
		return err
	}
	if !request.Links.Valid() {
		return Invalid("A statement follows links in the mode off, strong or all.")
	}
	if request.MaxRows < 0 || request.MaxRows > MaxStatementRows {
		return Invalid(fmt.Sprintf("A statement returns at most %d rows.", MaxStatementRows))
	}
	if len(request.Params) > 0 {
		trimmed := strings.TrimSpace(string(request.Params))
		if len(request.Params) > MaxStatementParamsBytes || !json.Valid(request.Params) || !strings.HasPrefix(trimmed, "{") {
			const kibibyte = 1 << 10
			return Invalid(fmt.Sprintf("Parameters are a JSON object of at most %d KiB.", MaxStatementParamsBytes/kibibyte))
		}
	}
	return nil
}

// checkBounds refuses an answer that is larger than the bounds the history was asked to keep to, and one whose coverage names a population that the caller may
// not read. The history is not trusted to have kept to either: what a window is sent is held to them here too.
func checkBounds(count, maximum int, coverage graphhistory.Coverage, allow []graphhistory.Population) error {
	if count > maximum || len(coverage.Unobserved) > MaxUnobserved {
		return resourcev2.NewError("INTERNAL", "Graph history returned more than the request allows.")
	}
	for _, population := range coverage.Unobserved {
		if !(graphhistory.Unit{Type: population.Type, Scope: population.Scope}).Within(population.Environment, allow) {
			return resourcev2.NewError("INTERNAL", "Graph history returned a population the caller may not read.")
		}
	}
	return nil
}

// checkCatalogTypes refuses a catalog that counts a type that no population of the allow list holds: that there is such a type is something the caller may not
// know. The names of relationships and label keys name no population, so what they count rests on the history, which must count nothing outside the list.
func checkCatalogTypes(types []graphhistory.CatalogEntry, allow []graphhistory.Population) error {
	for _, entry := range types {
		if !slices.ContainsFunc(allow, func(population graphhistory.Population) bool { return population.Type == entry.Name }) {
			return resourcev2.NewError("INTERNAL", "Graph history counted a type the caller may not read.")
		}
	}
	return nil
}
