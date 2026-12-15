package checks

import (
	"context"
	"slices"
	"time"
	"unicode/utf8"

	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/traits"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Evaluation is the result of one check on one subject, or on one part of it.
//
// What an Evaluation holds belongs to the receiver. The evidence of a result that fired is allocated for that result
// alone and no buffer of the binding refers to it, so a receiver may keep it as it is: the findings store does, without
// a copy, and nothing changes it afterwards. Part points into the storage of the parts of one evaluate call, which
// would stay in memory for as long as the pointer does, so a receiver that keeps a part copies it.
type Evaluation struct {
	// Check is the id of the check.
	Check string
	// Part is the element of the list of Each that the result is about. It is nil
	// for a check that judges the subject whole. An unknown result with no part,
	// from a check that has parts, says the whole list could not be judged, and it
	// holds for every part the check had on the subject.
	Part *resourcev2.Part
	// Result is what the evaluation decided.
	Result check.Result
}

// request is what an evaluation reads besides the program and the subject.
type request struct {
	// params are the values of the parameters of the check for the connection of
	// the subject, from paramSet.bind.
	params map[string]any
	// now is the time of the evaluation. A check that sets Clock reads it rounded
	// down to its step.
	now time.Time
	// fired are the parts of an Each check that have an open finding on the
	// subject. A part that the list no longer has clears. A check that judges the
	// subject whole ignores it.
	fired []resourcev2.Part
}

// evaluate judges a subject with the programs of one check, appends what it finds
// to dst and returns it with the CEL cost units the evaluation spent. A check that
// judges the subject whole gives one evaluation. A check with Each gives one for
// every element of the list, and one clear for every part of fired that the list
// no longer has. It gives one unknown with no part when the whole list cannot be
// judged: a list that does not evaluate, one that is too long, elements that have
// no key or the same key, or work that passes the cost limit. No element of such a
// list is judged, because the elements not reached would be taken for gone.
//
// An evaluation is a pure function of its arguments: it reads no clock, and the
// same arguments give the same results, with the same costs. The only error is
// the cancellation of ctx.
func (b *binding) evaluate(ctx context.Context, p *program, r request, dst []Evaluation) ([]Evaluation, uint64, error) {
	if err := ctx.Err(); err != nil {
		return dst, 0, err
	}
	b.meter = meter{spent: 0}
	b.act = activation{self: b.self, params: r.params, now: nil, element: nil, as: ""}
	if p.step > 0 {
		b.act.now = types.Timestamp{Time: r.now.Truncate(p.step).UTC()}
	}
	if fail := b.prepare(ctx, p); fail.failed() {
		if err := ctx.Err(); err != nil {
			return dst, 0, err
		}
		return append(dst, b.unknown(p, fail)), 0, nil
	}
	if p.data.Each == nil {
		if len(p.anchors) > 0 && b.excluded(p.anchors) {
			b.prefiltered++
			cleared := check.Result{Outcome: check.OutcomeClear, Reason: "", Detail: "", Message: "", Evidence: nil, Cost: 0}
			return append(dst, Evaluation{Check: p.data.ID, Part: nil, Result: cleared}), 0, nil
		}
		return append(dst, Evaluation{Check: p.data.ID, Part: nil, Result: b.judge(ctx, p)}), b.meter.spent, nil
	}
	return b.judgeEach(ctx, p, r.fired, dst)
}

// judge decides one thing, the subject or one element of its list, with the
// activation as it stands. It evaluates the predicate, and the evidence and the
// message of a check that fires. Its cost is what the evaluation spent in it.
func (b *binding) judge(ctx context.Context, p *program) check.Result {
	before := b.meter.spent
	var result check.Result
	value, fail := b.run(p.when)
	switch {
	case fail.failed():
		result = unknownResult(fail)
	case value == types.True:
		items := b.evidence(ctx, p)
		result = check.Result{
			Outcome:  check.OutcomeFire,
			Reason:   "",
			Detail:   "",
			Message:  b.message(ctx, p, items),
			Evidence: items,
			Cost:     0,
		}
	case value == types.False:
		result = check.Result{Outcome: check.OutcomeClear, Reason: "", Detail: "", Message: "", Evidence: nil, Cost: 0}
	default:
		result = unknownResult(failure{reason: check.ReasonInvalid, detail: detailBoolean})
	}
	result.Cost = b.meter.spent - before
	return result
}

func unknownResult(fail failure) check.Result {
	return check.Result{
		Outcome:  check.OutcomeUnknown,
		Reason:   fail.reason,
		Detail:   fail.detail,
		Message:  "",
		Evidence: nil,
		Cost:     0,
	}
}

// unknown is the evaluation of a check that could not be judged as a whole.
func (b *binding) unknown(p *program, fail failure) Evaluation {
	result := unknownResult(fail)
	result.Cost = b.meter.spent
	return Evaluation{Check: p.data.ID, Part: nil, Result: result}
}

// judgeEach judges every element of the list of Each.
func (b *binding) judgeEach(ctx context.Context, p *program, fired []resourcev2.Part, dst []Evaluation) ([]Evaluation, uint64, error) {
	each := p.data.Each
	start := len(dst)
	value, fail := b.run(p.in)
	if fail.failed() {
		return append(dst, b.unknown(p, fail)), b.meter.spent, nil
	}
	list, ok := value.(traits.Lister)
	if !ok {
		return append(dst, b.unknown(p, failure{reason: check.ReasonInvalid, detail: detailList})), b.meter.spent, nil
	}
	size, ok := list.Size().(types.Int)
	if !ok || size > MaxEachElements {
		return append(dst, b.unknown(p, failure{reason: check.ReasonOverBudget, detail: detailEachSize})), b.meter.spent, nil
	}
	kind := each.PartKind()
	// The parts are allocated together, and none is added beyond the size of the
	// list, so a pointer to one stays valid.
	parts := make([]resourcev2.Part, 0, size)
	clear(b.keys)
	b.act.as = each.As
	for i := range size {
		if err := ctx.Err(); err != nil {
			return dst[:start], 0, err
		}
		if b.meter.over() {
			return append(dst[:start], b.unknown(p, failure{reason: check.ReasonOverBudget, detail: detailCost})), b.meter.spent, nil
		}
		spentBefore := b.meter.spent
		b.act.element = list.Get(i)
		name, keyFail := b.keyOf(p)
		if keyFail.failed() {
			return append(dst[:start], b.unknown(p, keyFail)), b.meter.spent, nil
		}
		parts = append(parts, resourcev2.Part{Kind: kind, Name: name})
		result := b.judge(ctx, p)
		// The cost of an element is its key and its judgment.
		result.Cost = b.meter.spent - spentBefore
		dst = append(dst, Evaluation{Check: p.data.ID, Part: &parts[len(parts)-1], Result: result})
	}
	return b.clearGone(p, kind, fired, dst), b.meter.spent, nil
}

// keyOf evaluates the key of the element in the activation: the name of its part.
// Two elements may not have the same key, because a finding is one per part.
func (b *binding) keyOf(p *program) (string, failure) {
	value, fail := b.run(p.key)
	if fail.failed() {
		return "", fail
	}
	name, ok := value.(types.String)
	if !ok || name == "" || len(name) > resourcev2.MaxPartTextBytes || !utf8.ValidString(string(name)) {
		return "", failure{reason: check.ReasonInvalid, detail: detailKey}
	}
	if _, dup := b.keys[string(name)]; dup {
		return "", failure{reason: check.ReasonInvalid, detail: detailDuplicate}
	}
	b.keys[string(name)] = struct{}{}
	return string(name), noFailure()
}

// clearGone appends a clear for every part that fired before, and that the list no
// longer has, in the order of kind and name.
func (b *binding) clearGone(p *program, kind string, fired []resourcev2.Part, dst []Evaluation) []Evaluation {
	var gone []resourcev2.Part
	for _, part := range fired {
		if _, still := b.keys[part.Name]; !still || part.Kind != kind {
			gone = append(gone, part)
		}
	}
	slices.SortFunc(gone, comparePart)
	for i := range gone {
		dst = append(dst, Evaluation{
			Check: p.data.ID,
			Part:  &gone[i],
			Result: check.Result{
				Outcome: check.OutcomeClear, Reason: "", Detail: "", Message: "", Evidence: nil, Cost: 0,
			},
		})
	}
	return dst
}
