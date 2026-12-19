// Package budgets loads perf/budgets.yaml, the one file that defines "too slow" per machine
// tier, and checks it against the telemetry registry. A budget that names an undeclared metric,
// a unit the metric does not have, or a threshold the metric cannot resolve is a build error.
package budgets

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/registry"
)

// Units a budget can use besides the registry unit of its metric.
const (
	UnitRefreshInterval = "refresh_interval"
	UnitPer1000         = "per1000"
)

// Tier names, the values of omniview.machine.perf_tier. Only the low tier gates.
const (
	TierLow  = "low"
	TierMid  = "mid"
	TierHigh = "high"
)

// File is budgets.yaml.
type File struct {
	Version  int            `yaml:"version"`
	Defaults map[string]any `yaml:"defaults"`
	Budgets  []Budget       `yaml:"budgets"`
}

// Budget is one limit.
type Budget struct {
	ID         string             `yaml:"id"`
	SLI        string             `yaml:"sli"`
	Metric     string             `yaml:"metric"`
	Event      string             `yaml:"event"`
	Per        string             `yaml:"per"`
	Match      map[string]string  `yaml:"match"`
	Quantile   float64            `yaml:"quantile"`
	Unit       string             `yaml:"unit"`
	Tiers      map[string]float64 `yaml:"tiers"`
	Gate       bool               `yaml:"gate"`
	MinSamples float64            `yaml:"min_samples"`
	MinEvents  float64            `yaml:"min_events"`
	Owner      string             `yaml:"owner"`
	Note       string             `yaml:"note"`
	Wkperf     map[string]string  `yaml:"wkperf"`
}

// Load reads a budgets file. Unknown keys are an error.
func Load(p string) (*File, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse decodes a budgets file. Unknown keys are an error.
func Parse(raw []byte) (*File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("budgets: %w", err)
	}
	if f.Version != 1 {
		return nil, fmt.Errorf("budgets: unsupported version %d", f.Version)
	}
	return &f, nil
}

// Check returns every way f disagrees with the registry, one message per problem. Each message
// starts with the budget id. An empty result means the file is valid.
func Check(f *File, policy *registry.Policy) []string {
	c := checker{policy: policy, reg: policy.Registry(), problems: nil}
	seen := map[string]bool{}
	for i := range f.Budgets {
		b := &f.Budgets[i]
		name := b.ID
		if name == "" {
			name = fmt.Sprintf("budgets[%d]", i)
			c.addf(name, "id is required")
		} else if seen[b.ID] {
			c.addf(name, "duplicate id")
		}
		seen[b.ID] = true
		if strings.TrimSpace(b.Owner) == "" {
			c.addf(name, "owner is required")
		}
		c.budget(name, b)
	}
	return c.problems
}

type checker struct {
	policy   *registry.Policy
	reg      *registry.Registry
	problems []string
}

func (c *checker) addf(id, format string, args ...any) {
	c.problems = append(c.problems, id+": "+fmt.Sprintf(format, args...))
}

func (c *checker) budget(id string, b *Budget) {
	c.tiers(id, b)
	rate := b.Unit == UnitPer1000
	m, sig, name, ok := c.source(id, b, rate)
	if !ok {
		return
	}
	// A metric with an empty attribute list is a span-metric: it carries its spans' attributes.
	c.match(id, b, sig, name, m == nil || len(m.Attributes) > 0)

	if rate {
		c.rate(id, b, m)
		return
	}
	if b.Per != "" {
		c.addf(id, "per is only for unit %s", UnitPer1000)
	}
	if m == nil {
		return
	}
	if m.Instrument != registry.InstrumentHistogram {
		c.addf(id, "unit %q needs a histogram, metric %q is a %s", b.Unit, b.Metric, m.Instrument)
		return
	}
	if b.Quantile <= 0 || b.Quantile >= 1 {
		c.addf(id, "quantile must be between 0 and 1 for a histogram budget, got %v", b.Quantile)
	}
	if got := b.Unit; got != m.Unit && (got != UnitRefreshInterval || m.Unit != "ms") {
		c.addf(id, "unit %q does not match metric %q unit %q", b.Unit, b.Metric, m.Unit)
		return
	}
	if b.Unit == UnitRefreshInterval || m.Exponential() {
		return
	}
	for _, tier := range sortedTiers(b.Tiers) {
		if v := b.Tiers[tier]; !slices.Contains(m.Buckets, v) {
			c.addf(id, "tier %s threshold %v is not a bucket bound of %s %v", tier, v, b.Metric, m.Buckets)
		}
	}
}

// source resolves what the budget measures: a declared metric (m is set) or a declared event.
func (c *checker) source(id string, b *Budget, rate bool) (*registry.Metric, registry.Signal, string, bool) {
	switch {
	case b.Metric != "" && b.Event != "":
		c.addf(id, "set metric or event, not both")
	case b.Metric == "" && b.Event == "":
		c.addf(id, "metric or event is required")
	case b.Event != "":
		if !c.policy.Declared(registry.SignalEvent, b.Event) {
			c.addf(id, "event %q is not declared in the registry", b.Event)
			return nil, "", "", false
		}
		if !rate {
			c.addf(id, "an event budget must use unit %s, not %q", UnitPer1000, b.Unit)
		}
		return nil, registry.SignalEvent, b.Event, true
	default:
		m, found := c.reg.Metrics[b.Metric]
		if !found {
			c.addf(id, "metric %q is not declared in the registry", b.Metric)
			return nil, "", "", false
		}
		return m, registry.SignalMetric, b.Metric, true
	}
	return nil, "", "", false
}

func (c *checker) rate(id string, b *Budget, m *registry.Metric) {
	if b.Quantile != 0 {
		c.addf(id, "quantile is not allowed for unit %s", UnitPer1000)
	}
	if m != nil && m.Instrument != registry.InstrumentCounter {
		c.addf(id, "unit %s needs a counter, metric %q is a %s", UnitPer1000, b.Metric, m.Instrument)
	}
	if b.Per == "" {
		c.addf(id, "per is required for unit %s", UnitPer1000)
		return
	}
	d, ok := c.reg.Metrics[b.Per]
	switch {
	case !ok:
		c.addf(id, "per metric %q is not declared in the registry", b.Per)
	case d.Instrument != registry.InstrumentCounter && d.Instrument != registry.InstrumentHistogram:
		c.addf(id, "per metric %q must be a counter or a histogram, it is a %s", b.Per, d.Instrument)
	}
}

func (c *checker) tiers(id string, b *Budget) {
	if _, ok := b.Tiers[TierLow]; !ok {
		c.addf(id, "tiers.low is required (the low tier is the gate)")
	}
	for _, tier := range sortedTiers(b.Tiers) {
		if tier != TierLow && tier != TierMid && tier != TierHigh {
			c.addf(id, "unknown tier %q (want low, mid or high)", tier)
		}
		if b.Tiers[tier] <= 0 {
			c.addf(id, "tier %s threshold must be above 0", tier)
		}
	}
}

func (c *checker) match(id string, b *Budget, sig registry.Signal, name string, listed bool) {
	keys := make([]string, 0, len(b.Match))
	for k := range b.Match {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		attr, ok := c.reg.Attributes[k]
		if !ok {
			c.addf(id, "match key %q is not a declared attribute", k)
			continue
		}
		if listed && !c.policy.Allowed(sig, name, k) {
			c.addf(id, "match key %q is not an attribute of %s", k, name)
		}
		v := b.Match[k]
		if strings.ContainsAny(v, "*?[") {
			if _, err := path.Match(v, ""); err != nil {
				c.addf(id, "match value %q is not a valid glob", v)
			}
			continue
		}
		if !attr.AllowsValue(v) || (attr.ValuesFrom == "spans" && !c.policy.Declared(registry.SignalSpan, v)) {
			c.addf(id, "match value %q is not a declared value of %s", v, k)
		}
	}
}

func sortedTiers(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
