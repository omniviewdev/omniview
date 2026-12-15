package checks

import (
	"errors"
	"strings"
	"unicode/utf8"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/interpreter"

	"github.com/omniviewdev/omniview/backend/pkg/celprofile"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// The bounds of one evaluation, beyond the cost and memory limits of
// celprofile.
const (
	// MaxEachElements is the most elements an Each list may have. A check that
	// judges a longer list is unknown, and no element of it is judged: a part of
	// the list would resolve the findings of the elements it did not reach, and
	// which elements it reached would depend on the order of evaluation.
	MaxEachElements = 256
	// MaxDetailBytes bounds the Detail of an unknown result.
	MaxDetailBytes = 128
)

// The words of Detail that do not name anything of the check. They never carry
// text of the subject: a detail ends up in coverage and in logs, and the data of
// a subject may be sensitive.
const (
	detailCost      = "the cost limit of an evaluation stopped the check"
	detailMemory    = "the memory limit of an evaluation stopped the check"
	detailAbsent    = "a value that the expression reads is absent"
	detailFailed    = "the expression failed on the data of the subject"
	detailBoolean   = "the predicate did not give true or false"
	detailList      = "the list of each did not give a list"
	detailKey       = "an element of each has no usable key"
	detailDuplicate = "two elements of each have the same key"
	detailEachSize  = "the list of each has more elements than the limit"
)

// failure is the reason an evaluation, or a part of it, is unknown. The zero
// value is no failure.
type failure struct {
	reason check.Reason
	detail string
}

func (f failure) failed() bool { return f.reason != "" }

func noFailure() failure { return failure{reason: "", detail: ""} }

// unknownBecause returns the failure of a reason with a detail, cut to
// MaxDetailBytes on a character boundary.
func unknownBecause(reason check.Reason, detail string) failure {
	if len(detail) > MaxDetailBytes {
		detail = detail[:MaxDetailBytes]
		for !utf8.ValidString(detail) {
			detail = detail[:len(detail)-1]
		}
	}
	return failure{reason: reason, detail: detail}
}

// classify says why an error of CEL evaluation makes a result unknown. A limit
// of the profile is over-budget, a value that is not there is missing, and
// everything else that fails on data is invalid.
func classify(err error) failure {
	var stopped interpreter.EvalCancelledError
	if errors.As(err, &stopped) {
		if stopped.Cause == interpreter.CostLimitExceeded {
			return failure{reason: check.ReasonOverBudget, detail: detailCost}
		}
		if stopped.Cause == interpreter.MemoryLimitExceeded {
			return failure{reason: check.ReasonOverBudget, detail: detailMemory}
		}
	}
	message := err.Error()
	if strings.HasPrefix(message, "no such key") || strings.HasPrefix(message, "no such attribute") {
		return failure{reason: check.ReasonMissing, detail: detailAbsent}
	}
	return failure{reason: check.ReasonInvalid, detail: detailFailed}
}

// meter counts the CEL cost units that the evaluation in progress has spent.
type meter struct {
	spent uint64
}

// charge adds the cost of one CEL run. A run that a limit stopped spent at least
// that limit. It reports whether the evaluation as a whole has passed the cost
// limit, which a single run cannot do on its own.
func (m *meter) charge(details *cel.EvalDetails, err error) bool {
	if cost := details.ActualCost(); cost != nil {
		m.spent += *cost
	}
	var stopped interpreter.EvalCancelledError
	if errors.As(err, &stopped) && stopped.Cause == interpreter.CostLimitExceeded {
		m.spent = max(m.spent, celprofile.MaxCost+1)
	}
	return m.over()
}

// over reports whether the evaluation has spent more than the cost limit.
func (m *meter) over() bool { return m.spent > celprofile.MaxCost }
