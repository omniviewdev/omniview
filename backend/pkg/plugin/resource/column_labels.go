package resource

import (
	"context"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The label values that a column of a list draws (a column another plugin adds to the list's type). The host answers from
// what it holds of each row already: it opens no source, watches nothing and asks no plugin of a row. A value passes the
// SDK's rule of what may be said of a label ([resourcev2.HistoryPolicy.LabelDisposition]), and a sensitive type gives no
// label at all: what is withheld is not in the answer. A label cannot change without a new version of its row, so the
// window asks again for the rows that changed.

const (
	// The window asks for a list in calls of at most this many rows and labels.
	maxColumnRows   = 1000
	maxColumnLabels = 8
)

// ColumnLabelState says what of a label of a row is answered.
type ColumnLabelState string

const (
	// ColumnLabelValue is a label the row has, with its value.
	ColumnLabelValue ColumnLabelState = "value"
	// ColumnLabelNone is a label the row does not have.
	ColumnLabelNone ColumnLabelState = "none"
	// ColumnLabelUnknown is a label the host cannot tell: it does not hold the row's labels.
	ColumnLabelUnknown ColumnLabelState = "unknown"
	// ColumnLabelRefused is a label that may not be told: its type is sensitive or withholds it, it names a credential or is
	// shaped like one, or it is longer than a label that is recorded ([resourcev2.MaxHistoryLabelValueBytes]).
	ColumnLabelRefused ColumnLabelState = "refused"
)

// ColumnLabel is one label of one row. Value is there for ColumnLabelValue alone.
type ColumnLabel struct {
	State ColumnLabelState `json:"state"`
	Value string           `json:"value,omitempty"`
}

// ColumnLabelRow is what the host holds of a row: the incarnation of the object it read, and one label for each asked.
type ColumnLabelRow struct {
	Incarnation string        `json:"incarnation,omitempty"`
	Labels      []ColumnLabel `json:"labels"`
}

func errColumnLimit() error {
	return resourcev2.NewError("RESOURCE_LIMIT", "Too many rows or labels were asked at once.")
}

// columnBounds says whether so much may be asked, before anything of it is read.
func columnBounds(typ string, labels, keys []string) bool {
	return typ != "" && len(typ) <= maxShownKeyBytes && len(labels) <= maxColumnLabels && len(keys) <= maxColumnRows &&
		!slices.ContainsFunc(labels, func(label string) bool { return len(label) > maxLabelNameBytes })
}

// columnLabels answers one row for each key and in their order: nil for a row the host does not hold as a resource of the
// type, read under the authority of the asking connection.
//
//nolint:nonamedreturns // Deferred finishResource classifies the returned error.
func (c *controller) columnLabels(
	ctx context.Context, pluginID, connection, typ string, labels, keys []string,
) (_ []*ColumnLabelRow, retErr error) {
	if !columnBounds(typ, labels, keys) {
		return nil, errColumnLimit()
	}
	ctx, err := c.admit(ctx, "resource.ColumnLabels", invocation.Target{
		Provider: pluginID, Connection: connection, ResourceType: "", Object: "", Action: "", Scope: nil,
	})
	if err != nil {
		return nil, err
	}
	defer finishResource(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	if c.visuals == nil || ctx.Value(application.WindowKey) == nil || request.Principal().Kind() != invocation.KindWindow {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are answered to a window of the host.")
	}
	catalog, held := c.heldCatalog(pluginID, connection)
	if !held {
		if catalog, err = c.shownCatalog(ctx, pluginID, connection); err != nil {
			return nil, err
		}
	}
	rows := make([]*ColumnLabelRow, len(keys))
	at := typeIndex(&catalog, typ)
	if at < 0 {
		return rows, nil
	}
	history := catalog.Types[at].History
	authorities := c.shownAuthorities(pluginID)
	for i, key := range keys {
		// A key no row can have leaves that one row unanswered.
		if key == "" || len(key) > maxShownKeyBytes {
			continue
		}
		row, holding := c.visuals.Held(key)
		if !holding || row.Type != typ || row.Provider != catalog.Provider {
			continue
		}
		if authority, bound := authorities.Bound(pluginID, connection, row.Provider, row.Type); !bound || authority != row.Authority {
			continue
		}
		told := make([]ColumnLabel, len(labels))
		for j, label := range labels {
			value, has := row.Labels[label]
			told[j] = columnLabel(history, label, value, has, row.HasLabels)
		}
		rows[i] = &ColumnLabelRow{Incarnation: row.Incarnation, Labels: told}
	}
	return rows, nil
}

// columnLabel is what is said of one label of a row: the rule of the type comes first, so that a type that may tell nothing
// says nothing, not even that the row has no such label.
func columnLabel(history *resourcev2.HistoryPolicy, label, value string, has, hasLabels bool) ColumnLabel {
	switch {
	case history.LabelDisposition(label, value) != resourcev2.LabelRecord:
		return ColumnLabel{State: ColumnLabelRefused, Value: ""}
	case !hasLabels:
		return ColumnLabel{State: ColumnLabelUnknown, Value: ""}
	case !has:
		return ColumnLabel{State: ColumnLabelNone, Value: ""}
	}
	return ColumnLabel{State: ColumnLabelValue, Value: value}
}

// ColumnLabels answers the values of labels of rows of a list, for the columns that draw them: one row for each key and in
// their order, nil for a row the host does not hold. At most 1,000 rows and 8 labels in a call.
func (s *ServiceWrapper) ColumnLabels(
	ctx context.Context, pluginID, connectionID, resourceType string, labels, keys []string,
) ([]*ColumnLabelRow, error) {
	ctx = s.realmContext(ctx)
	ctrl, ok := s.Ctrl.(*controller)
	if !ok {
		return nil, resourcev2.NewError("UNSUPPORTED", "Labels are not answered here.")
	}
	return ctrl.columnLabels(ctx, pluginID, connectionID, resourceType, labels, keys)
}
