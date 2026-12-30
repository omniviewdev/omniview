package resource

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdkgraph "github.com/omniviewdev/plugin-sdk/pkg/v1/hostgraph"
	pb "github.com/omniviewdev/plugin-sdk/proto/v1/hostgraph"
)

// The transport of the host graph: what the host sets on the gRPC server that carries the service of one process generation. The SDK holds a request to its bounds and decodes it before it asks the service,
// and refuses a request that fails them without asking, so the service can neither charge nor audit what it never sees. An interceptor runs before the SDK reads a request and sees the status the call
// ends with; a stats handler sees the calls that gRPC refuses before any interceptor does, which are a unary request over the receive bound and one that does not decode. Every RPC of a generation is
// charged where it can still be refused for want of a place, and audited with the outcome that the plugin was told, whoever refused it.

// The text of the statuses that the transport gives, which are the SDK's own words for them.
const (
	hostGraphUnavailableText = "The host graph service is unavailable."
	hostGraphCancelledText   = "The call was cancelled."
	hostGraphTimeoutText     = "The call timed out."
	hostGraphFailedText      = "The host graph call failed."
	// hostGraphLocale marks the sentence that a status carries beside its class, as the SDK reads it.
	hostGraphLocale = "en"
	// hostGraphUnknownOperation is what the audit calls a method that the service has not.
	hostGraphUnknownOperation = "unknown"
)

// hostGraphOperationOf is the operation of the hub that a method of the service is, as the audit names it.
func hostGraphOperationOf(method string) string {
	switch method {
	case pb.HostGraph_Info_FullMethodName:
		return graphquery.OperationInfo
	case pb.HostGraph_Neighbourhood_FullMethodName:
		return graphquery.OperationNeighbourhood
	case pb.HostGraph_History_FullMethodName:
		return graphquery.OperationHistory
	case pb.HostGraph_Changes_FullMethodName:
		return graphquery.OperationChanges
	case pb.HostGraph_Find_FullMethodName:
		return graphquery.OperationFind
	case pb.HostGraph_Path_FullMethodName:
		return graphquery.OperationPath
	case pb.HostGraph_Diff_FullMethodName:
		return graphquery.OperationDiff
	case pb.HostGraph_Explain_FullMethodName:
		return graphquery.OperationExplain
	case pb.HostGraph_Coverage_FullMethodName:
		return graphquery.OperationCoverage
	case pb.HostGraph_Catalog_FullMethodName:
		return graphquery.OperationCatalog
	case pb.HostGraph_ActionRuns_FullMethodName:
		return graphquery.OperationActionRuns
	case pb.HostGraph_Watch_FullMethodName:
		return graphquery.OperationWatch
	}
	return hostGraphUnknownOperation
}

// ServerOptions are the options of the gRPC server that carries the service of this generation. [sdkgraph.Client.ServeHostGraph] takes them, and the options of its broker and of the SDK follow and
// win a conflict; a host that builds its own server sets them on it. A request is received up to the largest the SDK sends. Each RPC takes a place of the generation and a slot of the pool once its
// request has arrived and before the SDK reads it, and is refused with RESOURCE_LIMIT when it finds none in the wait of a call; each is audited once, as the plugin was told it came out, whether the SDK
// or the host refused it. A watch holds its place until the host holds the watch, and is audited then.
func (p *HostGraphProcess) ServerOptions() []grpc.ServerOption {
	return []grpc.ServerOption{
		grpc.MaxRecvMsgSize(sdkgraph.MaxRequestBytes),
		grpc.ChainUnaryInterceptor(p.unary),
		grpc.ChainStreamInterceptor(p.stream),
		grpc.StatsHandler(hostGraphStats{process: p}),
	}
}

// hostGraphCall is one RPC of a generation, from the interceptor that opened it to the row that the audit makes of it. The service finds it in the context of the call, and tells it the connections that
// only the host can name.
type hostGraphCall struct {
	process *HostGraphProcess
	event   HostGraphEvent
	release func()
	ended   bool
}

type hostGraphCallKey struct{}

// callOf is the call that the transport is serving, or none when the service is called without it.
func callOf(ctx context.Context) *hostGraphCall {
	call, _ := ctx.Value(hostGraphCallKey{}).(*hostGraphCall)
	return call
}

// connection tells the audit of the call a connection of the plugin, once. It is safe to call on no call.
func (c *hostGraphCall) connection(name string) {
	if c != nil && name != "" && !slices.Contains(c.event.Connections, name) {
		c.event.Connections = append(c.event.Connections, name)
	}
}

// open begins the call of a generation that is not retired, before its request is read.
func (p *HostGraphProcess) open(ctx context.Context, method string) (*hostGraphCall, error) {
	if tag, _ := ctx.Value(hostGraphTagKey{}).(*hostGraphTag); tag != nil {
		tag.entered.Store(true)
	}
	if !p.begin() {
		return nil, hostGraphUnavailable()
	}
	var event HostGraphEvent
	event.Operation = hostGraphOperationOf(method)
	return &hostGraphCall{process: p, event: event, release: nil, ended: false}, nil
}

// charge takes the place of the generation and the slot of the pool that the call runs on, and is refused when it finds none in the wait of a call. The call names its connections first, so that a call
// that is refused still says where it was made.
func (c *hostGraphCall) charge(ctx context.Context, request any) error {
	c.name(request)
	p := c.process
	admission := p.server.admission
	ctx, cancel := context.WithTimeout(ctx, admission.readTimeout)
	defer cancel()
	stop := context.AfterFunc(p.life, cancel)
	defer stop()
	release, err := admission.takeSlot(ctx, p.principal, admission.readTimeout)
	if err != nil {
		return refusal(err)
	}
	c.release = release
	return nil
}

// within is the context of the call as the service sees it.
func (c *hostGraphCall) within(ctx context.Context) context.Context {
	return context.WithValue(ctx, hostGraphCallKey{}, c)
}

// end audits the call as the plugin was told it came out, and then gives back what it held: the audit is part of the charged call. It answers what the call is to end with, which is the status of a
// generation that is retired when the call was overtaken by it. A call ends once, and what it is told afterwards is its own.
func (c *hostGraphCall) end(err error) error {
	if c.ended {
		return err
	}
	c.ended = true
	c.event.Outcome = outcomeOfStatus(err)
	c.process.record(c.event)
	if c.release != nil {
		c.release()
	}
	if c.process.isRetired() {
		return hostGraphUnavailable()
	}
	return err
}

// hostGraphUnavailable is the status of a call that the end of its generation overtook, as the SDK tells it.
func hostGraphUnavailable() error { return status.Error(codes.Unavailable, hostGraphUnavailableText) }

// name tells the audit of the call what the request names of the plugin's own connections: a handle names none, and another plugin's connection is not the plugin's to be told of.
func (c *hostGraphCall) name(request any) {
	switch r := request.(type) {
	case *pb.InfoRequest:
		c.own(r.GetPluginId(), r.GetConnection())
	case *pb.NeighbourhoodRequest:
		c.target(r.GetTarget())
	case *pb.HistoryRequest:
		c.target(r.GetTarget())
	case *pb.ChangesRequest:
		c.target(r.GetTarget())
		c.populations(r.GetConnections())
	case *pb.FindRequest:
		c.target(r.GetTarget())
	case *pb.PathRequest:
		c.target(r.GetFrom())
		c.target(r.GetTo())
	case *pb.DiffRequest:
		c.target(r.GetTarget())
	case *pb.ExplainRequest:
		c.target(r.GetFrom())
		c.target(r.GetTo())
	case *pb.CoverageRequest:
		c.target(r.GetTarget())
	case *pb.CatalogRequest:
		c.target(r.GetTarget())
	case *pb.ActionRunsRequest:
		c.target(r.GetTarget())
	case *pb.WatchRequest:
		c.target(r.GetRoot().GetTarget())
		c.populations(r.GetConnections())
	}
}

func (c *hostGraphCall) target(target *pb.Target) {
	if target.GetHandle() == "" {
		c.own(target.GetPluginId(), target.GetConnection())
	}
}

func (c *hostGraphCall) populations(connections []*pb.WatchConnection) {
	for _, connection := range connections[:min(len(connections), access.MaxConnections)] {
		c.own(connection.GetPluginId(), connection.GetConnection())
	}
}

func (c *hostGraphCall) own(plugin, connection string) {
	if plugin == "" || plugin == c.process.plugin {
		c.connection(connection)
	}
}

// outcomeOfStatus is how the status that a call ended with is told to the audit.
func outcomeOfStatus(err error) string {
	code := status.Code(err)
	if code == codes.OK {
		return hostGraphSucceeded
	}
	if code == codes.PermissionDenied || code == codes.Unauthenticated {
		return hostGraphRefused
	}
	if code == codes.Canceled {
		return hostGraphCancelled
	}
	return hostGraphFailed
}

// refusal is the status of a call that the transport refuses before the SDK reads it, told as the SDK tells the refusals of a service: a call that its context or the end of the generation cut short keeps
// the status of the context, and one that found no place or slot is RESOURCE_LIMIT with the host's sentence of the class, so that the plugin reads why. Nothing else is told.
func refusal(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, hostGraphCancelledText)
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, hostGraphTimeoutText)
	}
	var busy *resourcev2.ResourceOperationError
	if !errors.As(hostGraphError(err), &busy) || busy.Code != scopeCodeResourceLimit {
		return status.Error(codes.Internal, hostGraphFailedText)
	}
	refused := status.New(codes.ResourceExhausted, hostGraphFailedText)
	details := []protoadapt.MessageV1{&errdetails.ErrorInfo{Reason: busy.Code, Domain: sdkgraph.ErrorDomain, Metadata: nil}}
	if len(busy.Message) <= sdkgraph.MaxErrorMessageBytes {
		details = append(details, &errdetails.LocalizedMessage{Locale: hostGraphLocale, Message: busy.Message})
	}
	told, err := refused.WithDetails(details...)
	if err != nil {
		return refused.Err()
	}
	return told.Err()
}

// unary charges and audits a call that returns one answer.
func (p *HostGraphProcess) unary(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	call, err := p.open(ctx, info.FullMethod)
	if err != nil {
		return nil, err
	}
	if err = call.charge(ctx, request); err != nil {
		return nil, call.end(err)
	}
	reply, err := handler(call.within(ctx), request)
	if err = call.end(err); err != nil {
		return nil, err
	}
	return reply, nil
}

// stream charges and audits a call that returns a stream, which is a watch. Its request is read by the handler, so the stream charges the call when the handler has read it.
func (p *HostGraphProcess) stream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	call, err := p.open(stream.Context(), info.FullMethod)
	if err != nil {
		return err
	}
	return call.end(handler(srv, &hostGraphStream{ServerStream: stream, call: call, ctx: stream.Context()}))
}

// hostGraphStream is the stream of a watch as the handler of the SDK sees it: the call is charged when its request arrives, before the SDK reads it, and ends when the host holds the watch, as the SDK
// says it by sending the header. A watch holds no place afterwards.
type hostGraphStream struct {
	grpc.ServerStream
	call *hostGraphCall
	ctx  context.Context
}

func (w *hostGraphStream) Context() context.Context { return w.ctx }

func (w *hostGraphStream) RecvMsg(message any) error {
	if err := w.ServerStream.RecvMsg(message); err != nil {
		return err
	}
	if err := w.call.charge(w.ctx, message); err != nil {
		return err
	}
	w.ctx = w.call.within(w.ctx)
	return nil
}

// SendHeader is the SDK telling the plugin that the host holds the watch. The call ends first, so that the plugin cannot learn it was taken before it is audited, and a generation that was retired in the
// meantime is not told that it was.
func (w *hostGraphStream) SendHeader(header metadata.MD) error {
	if err := w.call.end(nil); err != nil {
		return err
	}
	return w.ServerStream.SendHeader(header)
}

// hostGraphTag follows one RPC from the stats handler, which tags it when it begins, to the interceptors, which mark it as theirs: what neither saw is what gRPC refused first.
type hostGraphTag struct {
	method  string
	entered atomic.Bool
}

type hostGraphTagKey struct{}

// hostGraphStats audits the calls that never reached an interceptor: a unary request over the receive bound, which gRPC refuses on reading its header, one that does not decode, and a method that the
// service has not. gRPC has read no more of them than a header, so they are audited and not charged, in the same aggregate as the rest.
type hostGraphStats struct{ process *HostGraphProcess }

var _ stats.Handler = hostGraphStats{process: nil}

func (hostGraphStats) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }

func (hostGraphStats) HandleConn(context.Context, stats.ConnStats) {}

func (hostGraphStats) TagRPC(ctx context.Context, info *stats.RPCTagInfo) context.Context {
	return context.WithValue(ctx, hostGraphTagKey{}, &hostGraphTag{method: info.FullMethodName, entered: atomic.Bool{}})
}

func (h hostGraphStats) HandleRPC(ctx context.Context, rpc stats.RPCStats) {
	end, ended := rpc.(*stats.End)
	if !ended || end.Error == nil {
		return
	}
	if tag, _ := ctx.Value(hostGraphTagKey{}).(*hostGraphTag); tag != nil && !tag.entered.Load() {
		h.process.refused(tag.method, end.Error)
	}
}

// refused audits a call that gRPC refused before the transport saw it.
func (p *HostGraphProcess) refused(method string, err error) {
	if !p.begin() {
		return
	}
	var event HostGraphEvent
	event.Operation, event.Outcome = hostGraphOperationOf(method), outcomeOfStatus(err)
	p.record(event)
}
