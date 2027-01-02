package mcprelay

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// ResourceLogsRequest asks for the newest lines of one resource.
type ResourceLogsRequest struct {
	// Signal is the logs signal that is read, as LogSignals lists it.
	Signal    signals.Descriptor
	Route     resourcev2.AccessRoute
	Reference resourcev2.ResourceReference
	// Target names sources: the one with this id, and those with a label of this value. Empty reads the default sources.
	Target string
	// TailLines is the number of lines wanted over all sources: 0 is [agentout.LogTailDefault].
	TailLines int64
}

// ResourceLogs are log lines, the oldest first.
type ResourceLogs struct {
	Lines []LogLine `json:"lines"`
	// Truncated says that the sources have more than these lines.
	Truncated bool `json:"truncated"`
}

// LogLine is one line of a log.
type LogLine struct {
	SourceID string `json:"source_id"`
	// Labels are the source's, one map for all of its lines.
	Labels    map[string]string `json:"labels"`
	Timestamp time.Time         `json:"timestamp"`
	Content   string            `json:"content"`
	// Origin is 0 for the running instance of the source, 1 for the one before it and 2 for a line that is not the source's own.
	Origin int `json:"origin"`
	// Level is from 1, trace, to 6, fatal, and 0 where it is not known.
	Level int `json:"level"`
}

// SignalHub is what [SignalLogs] reads through. [hub.Hub] implements it.
type SignalHub interface {
	ConnectionCatalog(
		ctx context.Context, caller invocation.Principal, connection access.Key, rules func(access.Key) bool, current func() error,
	) (hub.Catalog, error)
	Read(ctx context.Context, caller invocation.Principal, request hub.ReadRequest) (hub.ReadAnswer, error)
}

// SignalLogs reads logs through the signals hub. The relay has gated each call by the agent's telemetry permission for its one
// connection, so a read takes that connection in place of the hub's rules for agents, which are the graph's, and no source that
// a person bound to it.
type SignalLogs struct {
	Hub SignalHub
	// Serves says whether the plugin serves signals at all.
	Serves func(pluginID string) bool
	// Admit admits the reference of a read, and Current says whether what admitted it is still there.
	Admit   resource.ReferenceAdmitter
	Current func(admitted context.Context) error
}

var _ ResourceLogsReader = (*SignalLogs)(nil)

// only are the rules of a read of one connection.
func only(connection access.Key) func(access.Key) bool {
	return func(key access.Key) bool { return key == connection }
}

// LogSignals implements [ResourceLogsReader]. A plugin that cannot say now what it serves has none.
func (l *SignalLogs) LogSignals(ctx context.Context, pluginID string, route resourcev2.AccessRoute) ([]signals.Descriptor, error) {
	if !l.Serves(pluginID) {
		return nil, nil
	}
	caller, ok := invocation.PrincipalOf(ctx)
	if !ok {
		return nil, errAuthority
	}
	connection := access.Key{Plugin: pluginID, Connection: route.Connection}
	catalog, err := l.Hub.ConnectionCatalog(ctx, caller, connection, only(connection), nil)
	if err != nil {
		return nil, logsFailure(err)
	}
	var out []signals.Descriptor
	for i := range catalog.Descriptors {
		if claim := &catalog.Descriptors[i].Selected; claim.Descriptor.Kind == signals.KindLogs && claim.Status == signals.StatusOK {
			out = append(out, claim.Descriptor)
		}
	}
	return out, nil
}

// logSignalOf is the first of the logs signals that the type has.
func logSignalOf(list []signals.Descriptor, provider, typ string) *signals.Descriptor {
	at := slices.IndexFunc(list, func(one signals.Descriptor) bool {
		return slices.ContainsFunc(one.Applies.Targets, func(target signals.Target) bool { return target.Matches(provider, typ) })
	})
	if at < 0 {
		return nil
	}
	return &list[at]
}

// ReadResourceLogs implements [ResourceLogsReader].
func (l *SignalLogs) ReadResourceLogs(ctx context.Context, pluginID string, request ResourceLogsRequest) (*ResourceLogs, error) {
	tail := cmp.Or(request.TailLines, agentout.LogTailDefault)
	if tail < 1 || tail > agentout.LogTailMax {
		return nil, resourcev2.NewError(codeInvalidRequest, fmt.Sprintf("Tail must be between 1 and %d lines.", agentout.LogTailMax))
	}
	caller, ok := invocation.PrincipalOf(ctx)
	if !ok {
		return nil, errAuthority
	}
	admitted, err := l.Admit(ctx, opLogsCreateSession, pluginID, request.Route, request.Reference)
	if err != nil {
		return nil, err
	}
	rows := signals.RowsRead{
		Since: 0, Until: 0, Limit: int(tail), Cursor: "", Order: signals.OrderOldestFirst, Selection: targetSelection(&request.Signal, request.Target),
	}
	subject := resourcev2.Subject{Route: request.Route, Reference: &request.Reference, Part: nil}
	answer, err := l.Hub.Read(ctx, caller, hub.ReadRequest{
		QueryRequest: hub.QueryRequest{
			Subjects: []signals.QuerySubject{{PluginID: pluginID, Subject: subject}}, Signals: []string{request.Signal.ID},
			Window:     signals.ReadWindow{Current: nil, Range: nil, Rows: &rows},
			Current:    func() error { return l.Current(admitted) },
			Rules:      only(access.Key{Plugin: pluginID, Connection: request.Route.Connection}),
			Background: false,
		},
		MaxBytes: 0, MaxRows: int(tail), Cursor: "", Mode: hub.ReadFrames,
	})
	if err != nil {
		return nil, logsFailure(err)
	}
	return logsOf(&answer)
}

// targetSelection selects the source whose id is the target and those with a label of that value, and nothing without one. No
// rule is bound to the default sources: a target outside them, an init container, is the one that is wanted.
func targetSelection(signal *signals.Descriptor, target string) *signals.Selection {
	if target == "" {
		return nil
	}
	selection := signals.Selection{Rules: make([]signals.SourceRule, len(signal.Dimensions)), Include: []string{target}, Exclude: nil, Limit: 0}
	for i, dimension := range signal.Dimensions {
		where := signals.DimensionFilter{Key: dimension.Key, Values: []string{target}, Not: false}
		selection.Rules[i] = signals.SourceRule{DefaultsOnly: false, Text: "", Where: []signals.DimensionFilter{where}}
	}
	return &selection
}

// The columns of a logs frame, in the order that the SDK fixes.
const (
	logTimeField = iota
	logBodyField
	logSeverityField
	logSourceField
	logOriginField
)

// logsOf are the lines of an answer to one read of rows.
func logsOf(answer *hub.ReadAnswer) (*ResourceLogs, error) {
	out := &ResourceLogs{Lines: []LogLine{}, Truncated: answer.Truncated.Truncated}
	for i := range answer.Frames {
		frame := &answer.Frames[i]
		if frame.Meta.Status != signals.StatusOK {
			return nil, statusFailure(&frame.Meta)
		}
		out.Lines = appendLines(out.Lines, frame)
	}
	// Each frame is in order, and the lines of two may be of one time.
	slices.SortStableFunc(out.Lines, func(a, b LogLine) int { return a.Timestamp.Compare(b.Timestamp) })
	return out, nil
}

func appendLines(lines []LogLine, frame *signals.Frame) []LogLine {
	labels := make([]map[string]string, len(frame.Meta.Sources))
	for i, source := range frame.Meta.Sources {
		labels[i] = make(map[string]string, len(source.Labels))
		for _, label := range source.Labels {
			labels[i][label.Key] = label.Value
		}
	}
	fields := frame.Fields
	for row := range frame.Rows {
		source := fields[logSourceField].Refs[row] // The number of an entry is its position in the frame of a query.
		line := LogLine{
			SourceID: frame.Meta.Sources[source].ID, Labels: labels[source], Timestamp: time.UnixMicro(fields[logTimeField].TimeAt(row)).UTC(),
			Content: string(fields[logBodyField].Bytes(row)), Origin: int(fields[logOriginField].Codes[row]) - 1, Level: 0,
		}
		if severities := &fields[logSeverityField]; !severities.IsNull(row) {
			line.Level = int(severities.Codes[row])
		}
		lines = append(lines, line)
	}
	return lines
}

// statusFailure is why a read has no lines. The message of a status is always one of the host's sentences.
func statusFailure(meta *signals.Meta) error {
	for _, row := range hub.Table() {
		if row.Status == meta.Status && row.Sentence == meta.Message {
			return logsFailure(hub.NewError(row.Class))
		}
	}
	return logsFailure(grpcstatus.Error(codes.Internal, meta.Message))
}

// logsFailure is an error of the hub with its class as a code of the resource lanes, which choose by it what an agent reads.
func logsFailure(err error) error {
	return resourcev2.NewError(apperror.ForResource(err, "").Code, "The logs were not read.")
}
