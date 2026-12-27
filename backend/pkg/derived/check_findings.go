package derived

import (
	"slices"

	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// The facts the host says of an entity from the findings of its checks, for visual rules alone: an entity is shared by
// every connection that observes it, so what a plugin or an agent reads of one holds neither. The names are the host's:
// a plugin's fact of the same name is never read. Each is absent for an object with no open and confirmed finding.
const (
	// worstFact is the severity of the most severe finding.
	worstFact = "checks.worst"
	// countFact is how many findings there are, one that two connections hold counted once.
	countFact = "checks.count"
)

func hostSaid(name string) bool { return name == worstFact || name == countFact }

// forgetHostSaid takes the host's names from what is read of an entity or a part, whoever wrote a fact of one.
func forgetHostSaid(facts map[string]Value) {
	delete(facts, worstFact)
	delete(facts, countFact)
}

// CheckFinding is one open and confirmed finding on an object.
type CheckFinding struct {
	ID       string
	Severity severity.Severity
}

type checkConnection struct{ plugin, connection string }

// checkSummary is what the findings on one object say together. The zero value is of none.
type checkSummary struct {
	worst severity.Severity
	count int
}

// SetCheckFacts replaces what one connection says of its objects, by canonical address key. Nothing takes what it said
// away. The map is kept: the caller does not change it afterwards.
func (e *Engine) SetCheckFacts(plugin, connection string, byAddressKey map[string][]CheckFinding) {
	of := checkConnection{plugin: plugin, connection: connection}
	e.mu.Lock()
	before := e.checkSaid[of]
	if len(byAddressKey) == 0 {
		delete(e.checkSaid, of)
	} else {
		e.checkSaid[of] = byAddressKey
	}
	for key, held := range before {
		if !slices.Equal(held, byAddressKey[key]) {
			e.summarise(key)
		}
	}
	for key := range byAddressKey {
		if _, said := before[key]; !said {
			e.summarise(key)
		}
	}
	e.unlockAndWake()
}

// summarise computes what the connections say of one object, and queues its entity when a rule of its type reads what is
// another now.
func (e *Engine) summarise(key string) {
	var next checkSummary
	ids := map[string]struct{}{}
	for _, said := range e.checkSaid {
		for _, one := range said[key] {
			ids[one.ID] = struct{}{}
			if one.Severity.Rank() > next.worst.Rank() {
				next.worst = one.Severity
			}
		}
	}
	next.count = len(ids)
	if next.count == 0 {
		delete(e.checked, key)
	} else {
		e.checked[key] = next
	}
	n := e.entities[key]
	if n == nil || n.checks == next {
		return
	}
	held := n.checks
	n.checks = next
	for _, ref := range e.rulesFor(n.typeOf()).fields {
		if ref.field == worstFact && held.worst != next.worst || ref.field == countFact && held.count != next.count {
			e.enqueue(n, flagUser|flagPack)
			return
		}
	}
}

func (s checkSummary) lookup(name string) (Value, bool) {
	if s.count == 0 {
		return absent()
	}
	if name == worstFact {
		return stringValue(string(s.worst)), true
	}
	return numberValue(float64(s.count)), true
}
