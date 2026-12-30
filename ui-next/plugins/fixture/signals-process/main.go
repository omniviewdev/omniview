// The process behind the signals fixture (`fixture-h-signals`, ui-next/plugins/fixture/build.mjs, `buildSignalsProcess`): a plugin backend with the `signals` capability (provider.go) and the `resource` capability that it needs for a
// connection and resources to ask about. It is for development and checks and is in no shipped build.
//
//	station-1f0c3a9b72   the one connection, which starts at once. It has the stations `alpha` and `beta`.
//
// A station's load is a sine of the clock, a sample every 15 seconds with one in ten missing. A live log writes lines at the rate that the file `line-rate` next to bin/ says, in lines a second, and 5 without the file; it is read when a
// session opens. An event is added every 10 seconds.
//
//nolint:exhaustruct // A fixture sets the fields its one resource type needs; the SDK's other fields take their zero values on purpose.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/sdk"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/logs"
	signalsplugin "github.com/omniviewdev/plugin-sdk/pkg/signals/plugin"
	"github.com/omniviewdev/plugin-sdk/pkg/state"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	connectionName = "station"
	// coverageComplete is the coverage every answer of this process says.
	coverageComplete = "complete"

	sampleEvery = 15 * time.Second
	samples     = 240
	eventEvery  = 10 * time.Second

	defaultLineRate = 5
	maxLineRate     = 100_000
	// batchEvery is how often the lines that are due are written.
	batchEvery = 10 * time.Millisecond
	// heldLines is how many lines a read that does not follow answers with.
	heldLines = 100

	alpha = "alpha"
	beta  = "beta"

	// A station's load is loadMid plus loadSwing of a sine, one turn each 2π times sinePeriod samples, and every missingEvery sample is missing.
	loadMid      = 0.5
	loadSwing    = 0.4
	sinePeriod   = 20
	missingEvery = 10
	// loadTurnsApart sets the second station a quarter turn from the first.
	loadTurnsApart = 2
)

type client struct{}

type fixtureController = resource.Controller[client]

func main() {
	controller, err := newController()
	if err != nil {
		panic(err)
	}
	defer func() { _ = controller.Close() }()

	events := &eventLog{}
	go func() {
		for at := range time.Tick(eventEvery) {
			events.Add("The station was sampled.", at.UnixMicro())
		}
	}()

	plugin := sdk.NewPlugin(sdk.PluginOpts{ID: pluginID})
	plugin.RegisterCapability("resource", &resourceplugin.GRPCPlugin{Impl: controller, SettingsProvider: plugin.SettingsProvider})
	if err = signalsplugin.RegisterPlugin(plugin, newProvider(clockHistory, stationLines(installedRate), events)); err != nil {
		panic(err)
	}
	plugin.Serve()
}

// clockHistory is the samples of a station up to now, made from the clock.
func clockHistory(station string) []sample {
	phase := 0.0
	switch station {
	case alpha:
	case beta:
		phase = math.Pi / loadTurnsApart
	default:
		return nil
	}

	step := sampleEvery.Microseconds()
	last := time.Now().UnixMicro() / step
	history := make([]sample, 0, samples)
	for slot := last - samples + 1; slot <= last; slot++ {
		history = append(history, sample{at: slot * step, value: loadMid + loadSwing*math.Sin(float64(slot)/sinePeriod+phase), missing: slot%missingEvery == 0})
	}
	return history
}

// installedRate is the line rate that the installed plugin's directory says. The process runs from a private copy of the program, so the directory is the one the SDK opens, not the program's.
func installedRate() int {
	root, err := state.OpenPluginRoot(pluginID)
	if err != nil {
		return defaultLineRate
	}
	defer func() { _ = root.Close() }()
	return lineRate(root)
}

// lineRate is what the file `line-rate` of the plugin's directory says, in lines a second.
func lineRate(root *os.Root) int {
	text, err := root.ReadFile("line-rate")
	if err != nil {
		return defaultLineRate
	}
	rate, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil || rate < 1 || rate > maxLineRate {
		return defaultLineRate
	}
	return rate
}

// stationLines is the log of a station: lines that go on at the rate, which is asked when the stream opens, where follow is asked, and else the lines that are held, one a second up to now. Both keep the request's start, and the held ones its tail.
func stationLines(rate func() int) func(logs.OpenRequest) io.ReadCloser {
	return func(r logs.OpenRequest) io.ReadCloser {
		var since time.Time
		if r.SinceTime != nil {
			since = *r.SinceTime
		}
		if r.Follow {
			return newPaced(rate(), nil, since)
		}
		first := 1
		if r.TailLines > 0 && r.TailLines < heldLines {
			first = heldLines - int(r.TailLines) + 1
		}
		now := time.Now()
		var held strings.Builder
		for number := first; number <= heldLines; number++ {
			if at := now.Add(-time.Duration(heldLines-number) * time.Second); !at.Before(since) {
				held.WriteString(lineOf(number, at))
			}
		}
		return io.NopCloser(strings.NewReader(held.String()))
	}
}

// lineOf is a line as the source writes it, with the time of the line in front.
func lineOf(number int, at time.Time) string {
	return at.UTC().Format(time.RFC3339Nano) + " line " + strconv.Itoa(number) + " of the station log\n"
}

// paced is a stream of numbered lines that come at a rate until it is closed. It holds no more than the lines of one batch.
type paced struct {
	ticks <-chan time.Time
	stop  func()
	rate  int
	// owed is the lines that are due in thousandths: what a batch does not fill is carried to the next.
	owed    int
	written int
	// since is the time that lines are wanted from.
	since   time.Time
	pending bytes.Buffer
	closed  chan struct{}
	once    sync.Once
}

// newPaced makes the stream of a rate, in lines a second, written at each of the ticks, which are one every batchEvery; nil makes them of the clock. No line from before since is written.
func newPaced(rate int, ticks <-chan time.Time, since time.Time) io.ReadCloser {
	stop := func() {}
	if ticks == nil {
		ticker := time.NewTicker(batchEvery)
		ticks, stop = ticker.C, ticker.Stop
	}
	return &paced{ticks: ticks, stop: stop, rate: rate, since: since, closed: make(chan struct{})}
}

func (p *paced) Read(into []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	for p.pending.Len() == 0 {
		select {
		case <-p.closed:
			return 0, io.ErrClosedPipe
		case <-p.ticks:
		}
		p.owed += p.rate * int(batchEvery/time.Millisecond)
		now := time.Now()
		for ; p.owed >= int(time.Second/time.Millisecond); p.owed -= int(time.Second / time.Millisecond) {
			p.written++
			if !now.Before(p.since) {
				p.pending.WriteString(lineOf(p.written, now))
			}
		}
	}
	return p.pending.Read(into)
}

func (p *paced) Close() error {
	p.once.Do(func() {
		p.stop()
		close(p.closed)
	})
	return nil
}

func newController() (*fixtureController, error) {
	return resource.NewController(resource.Config[client]{
		Catalog:       catalog,
		Registrations: []resource.Registration[client]{{Type: resourceType, Enumerate: enumerate, Get: get}},
		Lifecycle: &resource.Lifecycle[client]{
			LoadConnections: func(context.Context) ([]types.Connection, error) {
				return []types.Connection{{ID: connectionID, Name: connectionName}}, nil
			},
			CreateClient:  func(context.Context, types.Connection) (*client, error) { return &client{}, nil },
			DestroyClient: func(context.Context, *client) error { return nil },
			CheckConnection: func(_ context.Context, connection types.Connection, _ *client) (types.ConnectionStatus, error) {
				return types.ConnectionStatus{Connection: &connection, Status: types.ConnectionStatusConnected}, nil
			},
		},
	})
}

func representation() resource.Representation {
	return resource.Representation{ID: "native", Revision: "1"}
}

func catalog(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
	if err := ctx.Err(); err != nil {
		return resource.Catalog{}, err
	}
	if request.Route.Connection != connectionID {
		return resource.Catalog{}, resource.NewError("NOT_FOUND", "unknown connection")
	}

	return resource.Catalog{Provider: pluginID, Revision: "1", Coverage: resource.Coverage{Kind: coverageComplete}, Types: []resource.ResourceType{{
		Type: resourceType, DisplayName: "Stations",
		Representations: []resource.Representation{representation()}, DefaultRepresentation: "native",
		Capabilities: []resource.Capability{{Operation: resource.OperationEnumerate}, {Operation: resource.OperationGet}},
	}}}, nil
}

func record(target resource.ReadTarget, id string) (resource.Record, error) {
	bodyJSON, err := json.Marshal(map[string]string{"name": id})
	if err != nil {
		return resource.Record{}, err
	}
	body, err := resource.JSONToValue(bodyJSON)
	if err != nil {
		return resource.Record{}, err
	}

	return resource.Record{
		Reference: resource.ResourceReference{Address: resource.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: target.Type, ID: id}},
		Body:      body, Representation: representation(), Coverage: resource.Coverage{Kind: coverageComplete},
	}, nil
}

func enumerate(ctx context.Context, _ *client, input resource.EnumerateRequest) (resource.SourcePage, error) {
	if err := ctx.Err(); err != nil {
		return resource.SourcePage{}, err
	}
	if input.Cursor != nil {
		return resource.SourcePage{}, resource.NewError("INVALID_REQUEST", "no continuation cursor")
	}
	ids := [...]string{alpha, beta}
	records := make([]resource.Record, 0, len(ids))
	for _, id := range ids {
		item, err := record(input.Target, id)
		if err != nil {
			return resource.SourcePage{}, err
		}
		records = append(records, item)
	}
	count := strconv.Itoa(len(records))

	return resource.SourcePage{Records: records, Count: resource.Count{Kind: "exact", Value: &count}, Coverage: resource.Coverage{Kind: coverageComplete}, Consistency: "bestEffort"}, nil
}

func get(ctx context.Context, _ *client, input resource.GetRequest) (resource.Record, error) {
	if err := ctx.Err(); err != nil {
		return resource.Record{}, err
	}
	address := input.Reference.Address
	if address.Type != resourceType || (address.ID != alpha && address.ID != beta) {
		return resource.Record{}, resource.NewError("NOT_FOUND", "unknown record")
	}

	return record(resource.ReadTarget{Route: input.Route, Provider: address.Provider, Authority: address.Authority, Type: address.Type, Representation: input.Representation}, address.ID)
}
