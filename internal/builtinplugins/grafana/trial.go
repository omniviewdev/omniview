package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// A test takes three steps: the server answered, it accepted the sign-in, and it has data. What failed is said by the
// steps, and by one issue whose field is the address or the UID where the failure is one of them. No step and no issue
// holds anything that a server answered.

const (
	// sampleStep is between two points of a sample, which is the last hour.
	sampleStep = time.Minute
	// The sample has sampleShare of sampleShares of the time that is left of a test.
	sampleShare, sampleShares = 3, 4
	// paramQuery is the parameter of the Prometheus API that holds the query.
	paramQuery = "query"
)

// trial is what a test found so far.
type trial struct {
	result signals.TestResult
}

func newTrial() *trial {
	skipped := func(step signals.CheckStep) signals.TestCheck {
		return signals.TestCheck{Step: step, Result: signals.CheckSkipped, Milliseconds: 0}
	}
	return &trial{result: signals.TestResult{
		OK: false, Issues: nil, Sample: nil, Choices: nil,
		Checks: []signals.TestCheck{skipped(signals.CheckAnswered), skipped(signals.CheckSignedIn), skipped(signals.CheckHasData)},
	}}
}

// mark says what became of a step and how long it took.
func (t *trial) mark(step signals.CheckStep, result signals.CheckResult, took time.Duration) {
	for i := range t.result.Checks {
		if t.result.Checks[i].Step == step {
			t.result.Checks[i].Result, t.result.Checks[i].Milliseconds = result, took.Milliseconds()
		}
	}
}

func (t *trial) fail(field string, code signals.SettingIssueCode) *signals.TestResult {
	t.result.Issues = []signals.SettingIssue{{Field: field, Code: code}}
	return &t.result
}

// try tests the datasource of the call. The first request says whether the server answers and takes the sign-in: a query
// that needs no data, or, of a Grafana with no UID yet, the list of its data sources. A Grafana also offers the UIDs of
// its Prometheus data sources. late says that the server did not answer in time, which the caller may say in its own
// words.
func (c call) try(ctx context.Context) (*signals.TestResult, bool) {
	out := newTrial()
	grafana := c.target.kind() == kindGrafana
	chosen := !grafana || c.target.value(settingUID) != ""
	var sources []signals.TestChoice
	var err error
	started := time.Now()
	if chosen {
		err = c.probe(ctx)
	} else {
		sources, err = c.sources(ctx)
	}
	took := time.Since(started)
	switch {
	case errors.Is(err, errCredential):
		// The server was not asked: the sign-in that the datasource needs cannot be read.
		return out.fail("", signals.IssueRequired), false
	case errors.Is(err, errDeadline), errors.Is(err, errUnreachable), errors.Is(err, errStopped):
		out.mark(signals.CheckAnswered, signals.CheckFailed, took)
		return out.fail("", signals.IssueUnreachable), errors.Is(err, errDeadline)
	}
	out.mark(signals.CheckAnswered, signals.CheckPassed, took)
	switch {
	case errors.Is(err, errForbidden):
		// The server knows who asks and does not let them read. With no sign-in there is nothing that it knows.
		if c.lease != nil {
			out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
		}
		if !chosen {
			// A token that may not list the data sources may still query the one that the person names. Nothing was asked
			// for its data.
			return out.fail(settingUID, signals.IssueRequired), false
		}
		if c.lease != nil {
			out.mark(signals.CheckHasData, signals.CheckFailed, 0)
		}
		return out.fail("", signals.IssueUnauthorized), false
	case errors.Is(err, errDenied):
		out.mark(signals.CheckSignedIn, signals.CheckFailed, 0)
		return out.fail("", signals.IssueUnauthorized), false
	case errors.Is(err, errNotFound) && grafana && chosen:
		return c.missing(ctx, out), false
	case errors.Is(err, errNotAPI):
		out.mark(signals.CheckHasData, signals.CheckFailed, 0)
		return out.fail(settingURL, signals.IssueFailed), false
	case err != nil:
		out.mark(signals.CheckHasData, signals.CheckFailed, 0)
		return out.fail("", signals.IssueFailed), false
	}
	out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
	if !chosen {
		out.result.Choices = offered(sources)
		return out.fail(settingUID, signals.IssueRequired), false
	}
	if grafana {
		// Not being allowed to list them fails no test of the one that is named.
		if sources, err = c.sources(ctx); err == nil {
			out.result.Choices = offered(sources)
		}
	}
	return c.read(ctx, out), false
}

// missing says why a Grafana does not serve the data source of the UID. One that lists the UID and has no way to it by
// its UID is too old for what Omniview asks; one that does not list it has no such data source; and what lists nothing is
// no Grafana.
func (c call) missing(ctx context.Context, out *trial) *signals.TestResult {
	out.mark(signals.CheckHasData, signals.CheckFailed, 0)
	sources, err := c.sources(ctx)
	if err != nil && !errors.Is(err, errForbidden) {
		return out.fail(settingURL, signals.IssueFailed)
	}
	out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
	uid := c.target.value(settingUID)
	if slices.ContainsFunc(sources, func(s signals.TestChoice) bool { return s.Value == uid }) {
		return out.fail(settingURL, signals.IssueFailed)
	}
	if err == nil {
		out.result.Choices = offered(sources)
	}
	return out.fail(settingUID, signals.IssueFailed)
}

func offered(sources []signals.TestChoice) *signals.TestChoices {
	if len(sources) == 0 {
		return nil
	}
	return &signals.TestChoices{Field: settingUID, Choices: sources, More: false}
}

// sources lists the Prometheus data sources of a Grafana. Their names are shown as they are, so an answer that holds the
// token is refused.
func (c call) sources(ctx context.Context) ([]signals.TestChoice, error) {
	u, err := c.address("/api/datasources")
	if err != nil {
		return nil, err
	}
	c.verbatim = true
	body, err := c.send(ctx, u, nil)
	if err != nil {
		return nil, err
	}
	var listed []struct {
		UID  string `json:"uid"`
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if json.Unmarshal(body, &listed) != nil {
		return nil, errNotAPI
	}
	var out []signals.TestChoice
	for _, source := range listed {
		if source.Type == kindPrometheus && datasourceUID.MatchString(source.UID) {
			out = append(out, signals.TestChoice{Value: source.UID, Name: source.Name})
		}
	}
	return out, nil
}

// probe asks the datasource for the one value that every Prometheus has.
func (c call) probe(ctx context.Context) error {
	u, err := c.api("/api/v1/query")
	if err != nil {
		return err
	}
	_, err = c.asked(ctx, u, url.Values{paramQuery: {"vector(1)"}})
	return err
}

// asked sends one request of the Prometheus API and returns the data of its answer. An answer that is not one of the API
// is errNotAPI.
func (c call) asked(ctx context.Context, u *url.URL, form url.Values) (json.RawMessage, error) {
	body, err := c.send(ctx, u, form)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &answer) != nil || answer.Status == "" {
		return nil, errNotAPI
	}
	if answer.Status != "success" {
		return nil, errFailed
	}
	return answer.Data, nil
}

// sampled are the queries of a sample, of which the first that has data is shown: the CPU that the source's containers
// use, which not every source has, and else the number of its targets that are up, which every Prometheus that scrapes
// has.
func sampled() [2]struct{ name, unit, query string } {
	return [2]struct{ name, unit, query string }{
		{"CPU in use", string(unit.Cores), `sum(rate(container_cpu_usage_seconds_total{container!="",container!="POD"}[5m]))`},
		{"Targets up", string(unit.Count), `sum(up)`},
	}
}

// read takes the last step: it reads a sample. It has three quarters of the time that is left, so that a source that is
// slow to add up its data costs the sample and not the test.
func (c call) read(ctx context.Context, out *trial) *signals.TestResult {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)*sampleShare/sampleShares)
		defer cancel()
	}
	started := time.Now()
	var err error
	for _, wanted := range sampled() {
		var points []signals.SamplePoint
		if points, err = c.points(ctx, wanted.query, started); len(points) > 0 {
			out.mark(signals.CheckHasData, signals.CheckPassed, time.Since(started))
			out.result.OK = true
			out.result.Sample = &signals.TestSample{Name: wanted.name, Unit: wanted.unit, Value: points[len(points)-1].Value, Points: points}
			return &out.result
		}
		if errors.Is(err, errDenied) || errors.Is(err, errDeadline) {
			break
		}
	}
	took := time.Since(started)
	switch {
	// Not checked: the source answered and took the sign-in, and nothing is known of its data.
	case errors.Is(err, errDeadline):
		out.result.OK = true
	case err == nil:
		out.mark(signals.CheckHasData, signals.CheckFailed, took)
		out.result.OK = true
	case errors.Is(err, errDenied):
		out.mark(signals.CheckHasData, signals.CheckFailed, took)
		return out.fail("", signals.IssueUnauthorized)
	default:
		out.mark(signals.CheckHasData, signals.CheckFailed, took)
		return out.fail("", signals.IssueFailed)
	}
	return &out.result
}

// points reads the last hour of the first series of a query, at most as many points as a sample holds, oldest first. A
// value that is no finite number is no point.
func (c call) points(ctx context.Context, query string, now time.Time) ([]signals.SamplePoint, error) {
	u, err := c.api("/api/v1/query_range")
	if err != nil {
		return nil, err
	}
	end := now.Unix()
	start := end - int64((signals.MaxSamplePoints-1)*sampleStep/time.Second)
	data, err := c.asked(ctx, u, url.Values{
		paramQuery: {query}, "start": {strconv.FormatInt(start, 10)}, "end": {strconv.FormatInt(end, 10)},
		"step": {strconv.Itoa(int(sampleStep / time.Second))},
	})
	if err != nil {
		return nil, err
	}
	var matrix struct {
		Result []struct {
			Values [][2]json.RawMessage `json:"values"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &matrix) != nil {
		return nil, errNotAPI
	}
	if len(matrix.Result) == 0 {
		return nil, nil
	}
	values := matrix.Result[0].Values
	var out []signals.SamplePoint
	for _, pair := range values[max(0, len(values)-signals.MaxSamplePoints):] {
		at, atErr := strconv.ParseFloat(string(pair[0]), 64)
		value, valueErr := strconv.ParseFloat(strings.Trim(string(pair[1]), `"`), 64)
		if atErr != nil || valueErr != nil || math.IsNaN(value) || math.IsInf(value, 0) || at < 0 || at > float64(now.Unix()+1<<32) {
			continue
		}
		point := signals.SamplePoint{Time: int64(at * float64(time.Second/time.Microsecond)), Value: value}
		if len(out) == 0 || point.Time > out[len(out)-1].Time {
			out = append(out, point)
		}
	}
	return out, nil
}
