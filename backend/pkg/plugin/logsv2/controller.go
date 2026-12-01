package logsv2

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	internaltypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// errNotImplemented is what every call of the controller returns until its behavior is written.
var errNotImplemented = errors.New("logsv2: not implemented")

// Controller manages the log sessions of every plugin that serves log contract v2.
type Controller interface {
	internaltypes.Controller
	ServiceStartup(ctx context.Context, options application.ServiceOptions) error
	ServiceShutdown() error
	SetReferenceAdmitter(resource.ReferenceAdmitter)
	SetUIReferenceAdmitter(resource.ReferenceAdmitter)
	GetSupportedResources(pluginID string) []sdklogs.ResourceInfo
	CreateSession(ctx context.Context, pluginID, connectionID string, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error)
	UpdateSelection(
		ctx context.Context, pluginID, connectionID, sessionID string, selection sdklogs.SourceSelection, limit int32,
	) (sdklogs.SelectionResult, error)
	ListSources(ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.ListSourcesRequest) (*sdklogs.SourcePage, error)
	ListFacetValues(
		ctx context.Context, pluginID, connectionID, sessionID string, req sdklogs.FacetValuesRequest,
	) (*sdklogs.FacetValuePage, error)
	GetSession(ctx context.Context, pluginID, connectionID, sessionID string) (*sdklogs.Session, error)
	ListSessions(ctx context.Context, pluginID, connectionID string) ([]*sdklogs.Session, error)
	CloseSession(ctx context.Context, pluginID, connectionID, sessionID string) error
	ReadResourceLogs(ctx context.Context, pluginID string, request HeadlessRequest) (*hostlogs.HeadlessResult, error)
}

// HeadlessRequest asks for a finite read of the logs of one resource.
type HeadlessRequest struct{}

// clock is the time of the controller; a test moves its own.
type clock interface {
	AfterFunc(d time.Duration, f func()) timer
}

// timer is what a clock's AfterFunc returns.
type timer interface {
	Stop() bool
}

// limits are the bounds of the output a session holds for its window.
type limits struct {
	batchLines   int
	batchBytes   int
	flushAfter   time.Duration
	pendingCount int
	pendingBytes int
}

type controller struct {
	emitter             resource.EventEmitter
	ctx                 context.Context
	logger              logging.Logger
	clock               clock
	limits              limits
	connections         resource.ConnectionReader
	referenceAdmitter   resource.ReferenceAdmitter
	uiReferenceAdmitter resource.ReferenceAdmitter

	mu       sync.RWMutex
	plugins  map[string]*pluginStream
	sessions map[string]*session
}

// pluginStream is what the controller holds for a plugin that serves contract v2.
type pluginStream struct{}

// session is a session in the index.
type session struct {
	pluginID     string
	connectionID string
}

var _ Controller = (*controller)(nil)

// NewController returns the controller of log contract v2.
func NewController(logger logging.Logger, connections resource.ConnectionReader) Controller {
	return &controller{
		emitter:             resource.NoopEmitter{},
		ctx:                 nil,
		logger:              logger.Named("LogControllerV2"),
		clock:               nil,
		limits:              limits{},
		connections:         connections,
		referenceAdmitter:   nil,
		uiReferenceAdmitter: nil,
		mu:                  sync.RWMutex{},
		plugins:             make(map[string]*pluginStream),
		sessions:            make(map[string]*session),
	}
}

func (c *controller) SetReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.referenceAdmitter = admit
}

func (c *controller) SetUIReferenceAdmitter(admit resource.ReferenceAdmitter) {
	c.uiReferenceAdmitter = admit
}

func (c *controller) ServiceStartup(context.Context, application.ServiceOptions) error {
	return errNotImplemented
}

func (c *controller) ServiceShutdown() error { return errNotImplemented }

func (c *controller) OnPluginInit(string, config.PluginMeta) {}

func (c *controller) OnPluginStart(string, config.PluginMeta, internaltypes.PluginBackend) error {
	return errNotImplemented
}

func (c *controller) OnPluginStop(string, config.PluginMeta) error { return errNotImplemented }

func (c *controller) OnPluginShutdown(string, config.PluginMeta) error { return errNotImplemented }

func (c *controller) OnPluginDestroy(string, config.PluginMeta) error { return nil }

func (c *controller) ListPlugins() ([]string, error) { return nil, errNotImplemented }

func (c *controller) HasPlugin(string) bool { return false }

func (c *controller) GetSupportedResources(string) []sdklogs.ResourceInfo { return nil }

func (c *controller) CreateSession(context.Context, string, string, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
	return nil, errNotImplemented
}

func (c *controller) UpdateSelection(
	context.Context, string, string, string, sdklogs.SourceSelection, int32,
) (sdklogs.SelectionResult, error) {
	return sdklogs.SelectionResult{}, errNotImplemented
}

func (c *controller) ListSources(context.Context, string, string, string, sdklogs.ListSourcesRequest) (*sdklogs.SourcePage, error) {
	return nil, errNotImplemented
}

func (c *controller) ListFacetValues(
	context.Context, string, string, string, sdklogs.FacetValuesRequest,
) (*sdklogs.FacetValuePage, error) {
	return nil, errNotImplemented
}

func (c *controller) GetSession(context.Context, string, string, string) (*sdklogs.Session, error) {
	return nil, errNotImplemented
}

func (c *controller) ListSessions(context.Context, string, string) ([]*sdklogs.Session, error) {
	return nil, errNotImplemented
}

func (c *controller) CloseSession(context.Context, string, string, string) error {
	return errNotImplemented
}

func (c *controller) ReadResourceLogs(context.Context, string, HeadlessRequest) (*hostlogs.HeadlessResult, error) {
	return nil, errNotImplemented
}
