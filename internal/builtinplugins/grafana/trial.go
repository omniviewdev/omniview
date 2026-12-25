package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

// A test takes three steps: the server answered, it accepted the sign-in, and it has data. What failed is said by the
// steps, by the reason of one where the step and its result do not say it, and by one issue whose field is the address or
// the UID where the failure is one of them. No step and no issue holds anything that a server answered.

const (
	// sampleStep is between two points of a sample, which is the last hour.
	sampleStep = time.Minute
	// The sample has three parts in sampleShares of the time that is left of a test, and the list of a Grafana's data
	// sources that follows it one part in listShares.
	sampleParts, sampleShares = 3, 4
	listShares                = 2
	// maxListed is the most entries of a Grafana's list that are read, and maxRead the most values of a sample.
	maxListed = 10_000
	maxRead   = 4 * signals.MaxSamplePoints
	// The parameters of the Prometheus API that hold the query and the span.
	paramQuery, paramStart, paramEnd = "query", "start", "end"
)

// trial is what a test found so far.
type trial struct {
	result signals.TestResult
}

func newTrial() *trial {
	skipped := func(step signals.CheckStep) signals.TestCheck {
		return signals.TestCheck{Step: step, Result: signals.CheckSkipped, Milliseconds: 0, Reason: ""}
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

// why says why a step came out as it did.
func (t *trial) why(step signals.CheckStep, reason signals.CheckReason) {
	for i := range t.result.Checks {
		if t.result.Checks[i].Step == step {
			t.result.Checks[i].Reason = reason
		}
	}
}

// unreached is the test of a server that answered nothing that was read.
func (t *trial) unreached(err error, took time.Duration) *signals.TestResult {
	t.mark(signals.CheckAnswered, signals.CheckFailed, took)
	t.why(signals.CheckAnswered, reasonOf(err))
	// A certificate that is refused is of the address.
	if errors.Is(err, errUntrusted) || errors.Is(err, errWrongName) || errors.Is(err, errExpired) {
		return t.fail(settingURL, signals.IssueUnreachable)
	}
	return t.fail("", signals.IssueUnreachable)
}

// reasonOf is why a request that the server answered, or did not answer in time, was of no use, and none where the step
// and the issue say all.
func reasonOf(err error) signals.CheckReason {
	switch {
	case err == nil, errors.Is(err, errStopped):
		return ""
	case errors.Is(err, errWrongName):
		return signals.ReasonCertificateWrongName
	case errors.Is(err, errExpired):
		return signals.ReasonCertificateExpired
	case errors.Is(err, errUntrusted):
		return signals.ReasonCertificateUntrusted
	case errors.Is(err, errDeadline):
		return signals.ReasonTooSlow
	case errors.Is(err, errNoName):
		return signals.ReasonAddressNotFound
	case errors.Is(err, errConnectRefused):
		return signals.ReasonConnectionRefused
	case errors.Is(err, errLimited):
		return signals.ReasonLimitReached
	case errors.Is(err, errUnreachable):
		return ""
	case errors.Is(err, errDenied):
		return signals.ReasonNoPermission
	case errors.Is(err, errNotAPI):
		return signals.ReasonUnexpectedAnswer
	}
	return signals.ReasonServerError
}

// try tests the datasource of the call. The first request says whether the server answers and takes the sign-in: a query
// that needs no data, or, of a Grafana with no UID yet, the list of its data sources. A Grafana also offers the UIDs of
// its Prometheus data sources. late says that the server did not answer in time, which the caller may say in its own
// words.
func (c call) try(ctx context.Context) (*signals.TestResult, bool) {
	out := newTrial()
	grafana := c.target.kind() == kindGrafana
	chosen := !grafana || c.target.value(settingUID) != ""
	var sources listing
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
		return out.unreached(err, took), errors.Is(err, errDeadline)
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
			out.why(signals.CheckHasData, signals.ReasonNoPermission)
		}
		return out.fail("", signals.IssueUnauthorized), false
	case errors.Is(err, errDenied):
		out.mark(signals.CheckSignedIn, signals.CheckFailed, 0)
		return out.fail("", signals.IssueUnauthorized), false
	case errors.Is(err, errNotFound) && grafana && chosen:
		return c.missing(ctx, out), false
	case err != nil:
		out.mark(signals.CheckHasData, signals.CheckFailed, 0)
		out.why(signals.CheckHasData, reasonOf(err))
		if errors.Is(err, errNotAPI) {
			return out.fail(settingURL, signals.IssueFailed), false
		}
		return out.fail("", signals.IssueFailed), false
	}
	out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
	if !chosen {
		out.result.Choices = sources.offered()
		return out.fail(settingUID, signals.IssueRequired), false
	}
	result := c.read(ctx, out)
	if grafana {
		// Not being allowed to list them fails no test of the one that is named, and neither does a list that hangs.
		limited, cancel := within(ctx, 1, listShares)
		defer cancel()
		if sources, err = c.sources(limited); err == nil {
			result.Choices = sources.offered()
		}
	}
	return result, false
}

// within returns ctx with parts in shares of the time that is left of it.
func within(ctx context.Context, parts, shares int) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithTimeout(ctx, time.Until(deadline)*time.Duration(parts)/time.Duration(shares))
	}
	return context.WithCancel(ctx)
}

// missing says why a Grafana does not serve the data source of the UID. One that lists the UID and has no way to it by
// its UID is too old for what Omniview asks; one that does not list it has no such data source; and what answers the list
// with no list is no Grafana. A list that is refused or fails tells none of these apart, and blames nothing.
func (c call) missing(ctx context.Context, out *trial) *signals.TestResult {
	out.mark(signals.CheckHasData, signals.CheckFailed, 0)
	limited, cancel := within(ctx, 1, listShares)
	defer cancel()
	sources, err := c.sources(limited)
	switch {
	case errors.Is(err, errNotAPI):
		out.why(signals.CheckHasData, signals.ReasonUnexpectedAnswer)
		return out.fail(settingURL, signals.IssueFailed)
	case err != nil:
		// All that is known is that the data source was answered with an error.
		if errors.Is(err, errForbidden) {
			out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
		}
		reason := signals.ReasonServerError
		if errors.Is(err, errLimited) {
			reason = signals.ReasonLimitReached
		}
		out.why(signals.CheckHasData, reason)
		return out.fail("", signals.IssueFailed)
	}
	out.mark(signals.CheckSignedIn, signals.CheckPassed, 0)
	switch {
	case sources.named:
		out.why(signals.CheckHasData, signals.ReasonNotOffered)
		return out.fail(settingURL, signals.IssueFailed)
	// The UID may be among those that were not read.
	case sources.unread:
		return out.fail("", signals.IssueFailed)
	}
	out.result.Choices = sources.offered()
	return out.fail(settingUID, signals.IssueFailed)
}

// listing is what was read of a Grafana's list of data sources.
type listing struct {
	// choices are its Prometheus data sources, at most as many as a test offers, and more says that there are others.
	choices []signals.TestChoice
	more    bool
	// named says that the list holds the UID of the datasource as a Prometheus one, and unread that not all of it was
	// read.
	named, unread bool
}

func (l listing) offered() *signals.TestChoices {
	if len(l.choices) == 0 {
		return nil
	}
	return &signals.TestChoices{Field: settingUID, Choices: l.choices, More: l.more}
}

// sources lists the data sources of a Grafana. Their names are shown as they are, so an answer that holds the token is
// refused.
func (c call) sources(ctx context.Context) (listing, error) {
	var out listing
	u, err := c.address("/api/datasources")
	if err != nil {
		return out, err
	}
	c.verbatim = true
	body, err := c.send(ctx, u, nil)
	if err != nil {
		return out, err
	}
	type source struct {
		UID  string `json:"uid"`
		Name string `json:"name"`
		Type string `json:"type"`
	}
	uid := c.target.value(settingUID)
	out.unread, err = entries(body, maxListed, func(each source) {
		out.named = out.named || each.Type == kindPrometheus && each.UID == uid
		switch {
		case each.Type != kindPrometheus || !datasourceUID.MatchString(each.UID):
		case len(out.choices) == signals.MaxTestChoices:
			out.more = true
		default:
			out.choices = append(out.choices, signals.TestChoice{Value: each.UID, Name: each.Name})
		}
	})
	out.more = out.more || out.unread
	return out, err
}

// entries reads a JSON array one entry at a time, at most most of them, so that what a server answers is not all decoded
// for the little that is said of it. It reports whether entries were left, and no array at all is no entries.
func entries[T any](data []byte, most int, take func(T)) (bool, error) {
	if len(data) == 0 {
		return false, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	opening, err := decoder.Token()
	switch {
	case err != nil:
		return false, errNotAPI
	case opening == nil:
		return false, nil
	case opening != json.Delim('['):
		return false, errNotAPI
	}
	for read := 0; decoder.More(); read++ {
		if read == most {
			return true, nil
		}
		var each T
		if decoder.Decode(&each) != nil {
			return false, errNotAPI
		}
		take(each)
	}
	return false, nil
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

// read takes the last step: it reads a sample. It has a share of the time that is left, so that a source that is slow to
// add up its data costs the sample and not the test. A source that has neither of the sampled numbers, as one that is
// filled by push may, is asked whether it has any label.
func (c call) read(ctx context.Context, out *trial) *signals.TestResult {
	ctx, cancel := within(ctx, sampleParts, sampleShares)
	defer cancel()
	started := time.Now()
	// first is the failure of the first query that failed, which a later query with no data does not take away.
	var first error
	for _, wanted := range sampled() {
		points, err := c.points(ctx, wanted.query, started)
		if len(points) > 0 {
			out.mark(signals.CheckHasData, signals.CheckPassed, time.Since(started))
			out.result.OK = true
			out.result.Sample = &signals.TestSample{Name: wanted.name, Unit: wanted.unit, Value: points[len(points)-1].Value, Points: points}
			return &out.result
		}
		if first == nil {
			first = err
		}
		if errors.Is(err, errDenied) || errors.Is(err, errDeadline) {
			break
		}
	}
	switch {
	// Not checked: the source answered and took the sign-in, and nothing is known of its data.
	case errors.Is(first, errDeadline):
		out.result.OK = true
	// A query that is refused, as one that is too heavy is, says nothing of the data either.
	case first == nil || errors.Is(first, errRefused):
		if has, err := c.labelled(ctx, started); err == nil {
			result := signals.CheckFailed
			if has {
				result = signals.CheckPassed
			}
			out.mark(signals.CheckHasData, result, time.Since(started))
		}
		out.result.OK = true
	default:
		out.mark(signals.CheckHasData, signals.CheckFailed, time.Since(started))
		// With no sign-in there is no permission that one lacks.
		if reason := reasonOf(first); c.lease != nil || reason != signals.ReasonNoPermission {
			out.why(signals.CheckHasData, reason)
		}
		if errors.Is(first, errDenied) {
			return out.fail("", signals.IssueUnauthorized)
		}
		return out.fail("", signals.IssueFailed)
	}
	return &out.result
}

// hour is the span of a sample, which ends at now, as the parameters of the Prometheus API say it.
func hour(now time.Time) (int64, int64) {
	return now.Add(-(signals.MaxSamplePoints - 1) * sampleStep).Unix(), now.Unix()
}

// labelled says whether the source has any label in the hour of a sample.
func (c call) labelled(ctx context.Context, now time.Time) (bool, error) {
	u, err := c.api("/api/v1/labels")
	if err != nil {
		return false, err
	}
	start, end := hour(now)
	u.RawQuery = url.Values{
		paramStart: {strconv.FormatInt(start, 10)}, paramEnd: {strconv.FormatInt(end, 10)}, "limit": {"1"},
	}.Encode()
	data, err := c.asked(ctx, u, nil)
	if err != nil {
		return false, err
	}
	found := false
	_, err = entries(data, 1, func(string) { found = true })
	return found, err
}

// points reads the last hour of the first series of a query, at most as many points as a sample holds, oldest first. A
// value that is no finite number is no point, and neither is one of a time outside the hour.
func (c call) points(ctx context.Context, query string, now time.Time) ([]signals.SamplePoint, error) {
	u, err := c.api("/api/v1/query_range")
	if err != nil {
		return nil, err
	}
	start, end := hour(now)
	data, err := c.asked(ctx, u, url.Values{
		paramQuery: {query}, paramStart: {strconv.FormatInt(start, 10)}, paramEnd: {strconv.FormatInt(end, 10)},
		"step": {strconv.Itoa(int(sampleStep / time.Second))},
	})
	if err != nil {
		return nil, err
	}
	var matrix struct {
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(data, &matrix) != nil {
		return nil, errNotAPI
	}
	type series struct {
		Values json.RawMessage `json:"values"`
	}
	var values json.RawMessage
	if _, err = entries(matrix.Result, 1, func(first series) { values = first.Values }); err != nil {
		return nil, err
	}
	var out []signals.SamplePoint
	_, err = entries(values, maxRead, func(pair [2]json.RawMessage) {
		at, atErr := strconv.ParseFloat(string(pair[0]), 64)
		value, valueErr := strconv.ParseFloat(strings.Trim(string(pair[1]), `"`), 64)
		if atErr != nil || valueErr != nil || math.IsNaN(value) || math.IsInf(value, 0) || at < float64(start) || at > float64(end) {
			return
		}
		point := signals.SamplePoint{Time: int64(at * float64(time.Second/time.Microsecond)), Value: value}
		if len(out) == 0 || point.Time > out[len(out)-1].Time {
			out = append(out, point)
		}
	})
	return out[max(0, len(out)-signals.MaxSamplePoints):], err
}
