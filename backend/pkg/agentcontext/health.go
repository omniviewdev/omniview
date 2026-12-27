package agentcontext

import "github.com/omniviewdev/plugin-sdk/pkg/severity"

// healthWithheld is what the health of an object of a withheld type reads: what a check finds says something of the
// values that it read.
const healthWithheld = "not shown for this type"

// MaxListedFindings is the most open findings of one object that an answer names.
const MaxListedFindings = 5

// Health is what the checks found on the resources of connections. Every method answers from memory.
type Health interface {
	// Findings is what the checks say of one object of a type, by the key of its address and the incarnation that the page
	// knows it by, empty where it says none. named says of which owners of checks a finding's check may be named: the
	// others are counted and not listed.
	Findings(plugin, connection, typ, addressKey, incarnation string, named func(owner string) bool) Findings
	// Follow has changed told when what Findings answers may be another, until the function it answers is called. changed
	// does not block, and may be called from any goroutine.
	Follow(changed func()) func()
}

// Findings is what the checks say of one object, as the findings section of its page shows it.
type Findings struct {
	// Uncovered is the word for why the checks do not cover the object's type, and empty where they do.
	Uncovered string
	// Open counts the open findings that are confirmed, Worst is the most severe of them and Listed are the first of them
	// that may be named, at most [MaxListedFindings].
	Open   int
	Worst  severity.Severity
	Listed []Finding
	// The findings that are counted and never listed.
	Suppressed, Snoozed, Resolving, Stale int
	// Checks counts the checks that are on for the object's type.
	Checks int
	// CouldNotJudge counts the checks that are known not to have judged the object, where the type is covered.
	CouldNotJudge int
}

// Finding is one open finding: which check made it, what the check is called and how severe it is. It holds no sentence
// and no evidence of the finding.
type Finding struct {
	Check, Title string
	Severity     severity.Severity
}

// answerHealth is what the checks say of an object. "Not checked", "could not judge" and no open finding read apart:
// Checked is false with why, CouldNotJudge counts checks, and Open is zero only of an object that is checked.
type answerHealth struct {
	Checked  bool              `json:"checked"`
	Why      string            `json:"why,omitempty"`
	Open     *int              `json:"open,omitempty"`
	Severity severity.Severity `json:"severity,omitempty"`
	Findings []answerFinding   `json:"findings,omitempty"`
	// What is counted and never listed.
	Suppressed    int `json:"suppressed,omitempty"`
	Snoozed       int `json:"snoozed,omitempty"`
	Resolving     int `json:"resolving,omitempty"`
	Stale         int `json:"stale,omitempty"`
	Checks        int `json:"checks,omitempty"`
	CouldNotJudge int `json:"couldNotJudge,omitempty"`
}

type answerFinding struct {
	Check    string            `json:"check"`
	Title    string            `json:"title,omitempty"`
	Severity severity.Severity `json:"severity"`
}

// health says what the checks found on a shown subject that is a resource. It is asked only of an object that every gate
// let through, and of one plugin: where two plugins own the connection of a subject that does not say its own, whose
// object it is is not known, and nothing is said of it. Nothing is asked for a type whose values are withheld.
func (r *pageReading) health(out *answerSubject, subject *Subject) {
	if out == nil || out.Kind != SubjectResource || out.plugin == "" {
		return
	}
	if !out.named() {
		out.Health = healthWithheld
		return
	}
	plugin, incarnation := out.plugin, ""
	if r.gate.PluginOn(plugin) && r.gate.ReadsTelemetry(plugin, subject.Route.Connection) {
		out.read = subject
	}
	if said := subject.Reference.Incarnation; said != nil {
		incarnation = *said
	}
	found := r.view.health.Findings(plugin, subject.Route.Connection, subject.Reference.Address.Type, subject.AddressKey, incarnation,
		func(owner string) bool { return r.gate.PluginContent(plugin) && r.gate.PluginContent(owner) })
	out.Health = healthOf(found)
}

func healthOf(found Findings) *answerHealth {
	out := new(answerHealth)
	out.Checked, out.Why = found.Uncovered == "", found.Uncovered
	// What is not checked says no count of none, and what was found all the same is said, as the page shows it.
	if out.Checked || found.Open > 0 {
		out.Open = &found.Open
	}
	out.Severity = found.Worst
	for _, one := range found.Listed {
		// A finding whose check's id cannot be shown as it is is only counted.
		if asIs(one.Check) {
			out.Findings = append(out.Findings, answerFinding{Check: one.Check, Title: shownText(one.Title), Severity: one.Severity})
		}
	}
	out.Suppressed, out.Snoozed, out.Resolving, out.Stale = found.Suppressed, found.Snoozed, found.Resolving, found.Stale
	out.Checks, out.CouldNotJudge = found.Checks, found.CouldNotJudge
	return out
}

// cutFinding takes the last listed finding out of the answer, of the focus first, and counts it.
func (a *answer) cutFinding() bool {
	for _, subject := range []*answerSubject{a.Focus, a.Subject} {
		if subject == nil {
			continue
		}
		if health, ok := subject.Health.(*answerHealth); ok && len(health.Findings) > 0 {
			health.Findings = health.Findings[:len(health.Findings)-1]
			a.Truncated.Findings++
			return true
		}
	}
	return false
}
