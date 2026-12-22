package checks

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/omniviewdev/plugin-sdk/pkg/celprofile"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// userOwner is the owner of a check that a person wrote.
	userOwner = "user"
	// MinClockStep is the shortest step of Check.Clock. A check that is judged
	// again at every step wakes the engine at that cadence, so a step below a second
	// would keep it busy for the sake of one check.
	MinClockStep = time.Second
)

// LoadError is one reason a check was not loaded. It names the check and the
// field of the check that is wrong. A check can have several, and a check that
// has one is not loaded while the other checks of its pack are.
type LoadError struct {
	// Check is the id of the check. It is empty for a problem of the pack.
	Check string
	// Field is the field of the check, in the words of the pack: severity,
	// params.window, each.in, evidence.before, when.
	Field string
	// Message says what is wrong with it.
	Message string
}

// Error implements error.
func (e LoadError) Error() string {
	if e.Check == "" {
		return e.Field + ": " + e.Message
	}
	return e.Check + ": " + e.Field + ": " + e.Message
}

// library is the set of loaded checks, by plugin. It is safe for concurrent use.
type library struct {
	mu       sync.RWMutex
	byPlugin map[string][]*compiled
}

func newLibrary() *library {
	return &library{mu: sync.RWMutex{}, byPlugin: make(map[string][]*compiled)}
}

// load turns the checks of the packs of a plugin into compiled checks, and
// replaces with them what the plugin had loaded. A check that cannot be loaded is
// reported and left out, and never stops the others of its pack. The id of a check
// is unique across plugins: a check whose id another plugin has loaded is refused.
// A check that is the same as the one the plugin had loaded is that one, with the
// programs it has compiled, so that a plugin that loads its pack again changes
// nothing.
func (l *library) load(plugin string, packs []check.Pack) []LoadError {
	var errs []LoadError
	var loaded []*compiled
	seen := make(map[string]struct{})
	for _, pack := range packs {
		if pack.Schema != check.PackSchema {
			errs = append(errs, LoadError{Check: "", Field: "schema", Message: fmt.Sprintf("the schema of a pack is %q", check.PackSchema)})
			continue
		}
		for _, data := range pack.Checks {
			if _, dup := seen[data.ID]; dup {
				errs = append(errs, LoadError{Check: data.ID, Field: "id", Message: "another check of the plugin has this id"})
				continue
			}
			one, problems := admit(plugin, data)
			errs = append(errs, problems...)
			if one != nil {
				seen[data.ID] = struct{}{}
				loaded = append(loaded, one)
			}
		}
	}
	slices.SortFunc(loaded, func(a, b *compiled) int { return strings.Compare(a.data.ID, b.data.ID) })
	l.mu.Lock()
	defer l.mu.Unlock()
	previous := l.byPlugin[plugin]
	kept := loaded[:0]
	for _, one := range loaded {
		if holder := l.holder(one.data.ID, plugin); holder != "" {
			errs = append(errs, LoadError{Check: one.data.ID, Field: "id", Message: "the plugin " + holder + " has loaded a check with this id"})
			continue
		}
		kept = append(kept, same(previous, one))
	}
	l.byPlugin[plugin] = kept
	return errs
}

// same returns the check of previous, which is ordered by id, that has the same id and the same data as one, or one.
func same(previous []*compiled, one *compiled) *compiled {
	at, found := slices.BinarySearchFunc(previous, one.data.ID, func(c *compiled, id string) int {
		return strings.Compare(c.data.ID, id)
	})
	if found && reflect.DeepEqual(previous[at].data, one.data) {
		return previous[at]
	}
	return one
}

// holder is the plugin, other than plugin, that has loaded a check with the id,
// or the empty text.
func (l *library) holder(id, plugin string) string {
	for _, other := range slices.Sorted(maps.Keys(l.byPlugin)) {
		if other == plugin {
			continue
		}
		if _, found := slices.BinarySearchFunc(l.byPlugin[other], id, func(c *compiled, id string) int {
			return strings.Compare(c.data.ID, id)
		}); found {
			return other
		}
	}
	return ""
}

// checks returns every loaded check, ordered by id.
func (l *library) checks() []*compiled {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var all []*compiled
	for _, plugin := range slices.Sorted(maps.Keys(l.byPlugin)) {
		all = append(all, l.byPlugin[plugin]...)
	}
	slices.SortFunc(all, func(a, b *compiled) int { return strings.Compare(a.data.ID, b.data.ID) })
	return all
}

// admit turns one check of a plugin's pack into a compiled check, or says what is
// wrong with it. It checks every field and reports every problem it finds.
func admit(plugin string, data check.Check) (*compiled, []LoadError) {
	c := &compiled{
		data: cloneCheck(data), owner: "", major: 0, step: 0, needsBody: false, params: nil,
		evidence: nil, template: nil, reads: nil, anchors: nil, mu: sync.Mutex{}, programs: nil,
	}
	var errs []LoadError
	c.admitIdentity(plugin, &errs)
	c.admitClassification(&errs)
	c.admitNeeds(&errs)
	c.admitClock(&errs)
	c.admitEach(&errs)
	c.admitEvidence(&errs)
	var paramErrs []LoadError
	c.params, paramErrs = newParamSet(data.ID, data.Params)
	errs = append(errs, paramErrs...)
	if len(errs) == 0 {
		c.readSet(&errs)
		c.admitAnchors()
	}
	if len(errs) == 0 {
		_, errs = c.programFor(nil)
	}
	if len(errs) > 0 {
		return nil, errs
	}
	return c, nil
}

// cloneCheck copies what a check holds by reference, so that a pack that the
// caller changes or reuses does not change a loaded check.
func cloneCheck(data check.Check) check.Check {
	data.Needs = slices.Clone(data.Needs)
	data.Evidence = maps.Clone(data.Evidence)
	data.Params = maps.Clone(data.Params)
	if data.Each != nil {
		each := *data.Each
		data.Each = &each
	}
	return data
}

func (c *compiled) admitIdentity(plugin string, errs *[]LoadError) {
	owner, name, ok := strings.Cut(c.data.ID, "/")
	switch {
	case !ok || owner == "" || name == "":
		c.failf(errs, "id", "the id of a check is <owner>/<name>")
	case owner != plugin && owner != userOwner:
		c.failf(errs, "id", "the owner of a check is the plugin that ships it, %s, or user", plugin)
	default:
		c.owner = owner
	}
	major, err := c.data.Major()
	if err != nil {
		c.failf(errs, "version", "%v", err)
	}
	c.major = major
}

func (c *compiled) admitClassification(errs *[]LoadError) {
	if err := check.ValidSeverity(c.data.Severity); err != nil {
		c.failf(errs, "severity", "%v", err)
	}
	if !c.data.Category.Valid() {
		c.failf(errs, "category", "the category of a check is one of %v", check.Categories())
	}
	if !c.data.Maturity.Valid() {
		c.failf(errs, "maturity", "the maturity of a check is one of %v", check.Maturities())
	}
	target := c.data.Target
	if target.Provider == "" || !typePattern(target.Type) {
		c.failf(errs, "target", `a target is a provider and a type: an exact type, "<prefix>/*" or "*"`)
	}
}

// typePattern admits an exact type, a "<prefix>/*" glob or "*", the grammar of the
// targets of visual rules.
func typePattern(pattern string) bool {
	if pattern == "*" {
		return true
	}
	if pattern == "" {
		return false
	}
	if prefix, glob := strings.CutSuffix(pattern, "/*"); glob {
		return prefix != "" && !strings.Contains(prefix, "*")
	}
	return !strings.Contains(pattern, "*")
}

// matches reports whether the target of the check covers a type of a provider.
func (c *compiled) matches(provider, typ string) bool {
	target := c.data.Target
	if target.Provider != provider {
		return false
	}
	switch {
	case target.Type == "*":
		return true
	case strings.HasSuffix(target.Type, "/*"):
		return strings.HasPrefix(typ, strings.TrimSuffix(target.Type, "*"))
	}
	return target.Type == typ
}

// admitNeeds refuses an input beyond the facts that the engine cannot give. The
// body is the one this part knows: every other kind of binding arrives with the
// engine that computes it.
func (c *compiled) admitNeeds(errs *[]LoadError) {
	for _, need := range c.data.Needs {
		if !need.Valid() {
			c.failf(errs, "needs", "unsupported binding kind %s", need)
		}
	}
	c.needsBody = slices.Contains(c.data.Needs, check.NeedBody)
	for _, name := range slices.Sorted(maps.Keys(c.data.Bind)) {
		c.failf(errs, "bind", "unsupported binding kind %s", bindingKind(c.data.Bind[name]))
	}
}

// bindingKind is the name, in a pack, of the one kind that a binding declares.
func bindingKind(binding check.Binding) string {
	switch {
	case binding.Related != nil:
		return "related"
	case binding.History != nil:
		return "history"
	case binding.Metric != nil:
		return "metric"
	case binding.Events != nil:
		return "events"
	case binding.Findings != nil:
		return "findings"
	case binding.Detector != nil:
		return "detector"
	}
	return "none"
}

func (c *compiled) admitClock(errs *[]LoadError) {
	if c.data.Clock == "" {
		return
	}
	step, err := time.ParseDuration(c.data.Clock)
	switch {
	case err != nil:
		c.failf(errs, "clock", "a clock is a duration, such as 1m")
	case step < MinClockStep:
		c.failf(errs, "clock", "a clock is at least %s", MinClockStep)
	default:
		c.step = step
	}
}

func (c *compiled) admitEach(errs *[]LoadError) {
	each := c.data.Each
	if each == nil {
		return
	}
	if !identifier(each.As) || each.As == selfVar || each.As == paramsVar || each.As == nowVar || each.As == "evidence" {
		c.failf(errs, "each.as", "the variable of each is a plain name other than self, params, now and evidence")
	}
	kind := each.PartKind()
	if kind == "" || len(kind) > resourcev2.MaxPartTextBytes || !utf8.ValidString(kind) {
		c.failf(errs, "each.part", "the kind of a part is text of at most %d bytes", resourcev2.MaxPartTextBytes)
	}
}

func (c *compiled) admitEvidence(errs *[]LoadError) {
	if len(c.data.Evidence) > MaxEvidenceItems {
		c.failf(errs, "evidence", "a check names at most %d evidence values", MaxEvidenceItems)
	}
	for _, name := range slices.Sorted(maps.Keys(c.data.Evidence)) {
		if !identifier(name) {
			c.failf(errs, "evidence."+name, "the name of an evidence value is a plain name")
			continue
		}
		c.evidence = append(c.evidence, evidenceSource{name: name, expression: c.data.Evidence[name]})
	}
	as := ""
	if c.data.Each != nil {
		as = c.data.Each.As
	}
	template, problem := parseTemplate(c.data.Message, c.evidence, as)
	if problem != "" {
		c.failf(errs, "message", "%s", problem)
	}
	c.template = template
}

// admitAnchors finds the tests of facts that the predicate of a check that judges the subject whole cannot pass without. The
// predicate has parsed: readSet did it.
func (c *compiled) admitAnchors() {
	if c.data.Each != nil {
		return
	}
	parser, err := celprofile.Parser()
	if err != nil {
		return
	}
	if ast, issues := parser.Parse(c.data.When); issues.Err() == nil {
		c.anchors = anchorsOf(ast)
	}
}

// readSet finds the facts the check reads, from the syntax of its expressions
// and before any of them is type-checked: a fact that is read by a name that is
// not a literal is refused, and the body is read only by a check that needs it.
// The facts that the predicate reads, and does not test for presence, are
// required: a subject that lacks one makes the check unknown without running CEL.
func (c *compiled) readSet(errs *[]LoadError) {
	parser, err := celprofile.Parser()
	if err != nil {
		c.failf(errs, "env", "%v", err)
		return
	}
	plain, optional, explained := make(map[string]bool), make(map[string]bool), make(map[string]bool)
	read := func(field, source string, decides bool) {
		ast, problem := c.parse(parser, source)
		if problem != "" {
			c.failf(errs, field, "%s", problem)
			return
		}
		found, problem := analyze(ast)
		switch {
		case problem != "":
			c.failf(errs, field, "%s", problem)
		case found.usesBody && !c.needsBody:
			c.failf(errs, field, "the expression reads self.body, so the check must list %q in needs", check.NeedBody)
		}
		for _, fact := range found.reads {
			explained[fact.name] = true
			switch {
			case !decides:
			case fact.optional:
				optional[fact.name] = true
			default:
				plain[fact.name] = true
			}
		}
	}
	if each := c.data.Each; each != nil {
		read("each.in", each.In, true)
		read("each.key", each.KeyExpression(), true)
	}
	read("when", c.data.When, true)
	for _, source := range c.evidence {
		read("evidence."+source.name, source.expression, false)
	}
	for _, part := range c.template {
		if part.path != "" {
			read("message", part.path, false)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(explained)) {
		c.reads = append(c.reads, factSpec{name: name, required: plain[name] && !optional[name]})
	}
}

// factSpec is a fact that a check reads. It is required when the predicate reads
// it and does not test it for presence.
type factSpec struct {
	name     string
	required bool
}
