package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The kinds of a value that holds others.
const kindMap, kindList = "map", "list"

// Projected is what the check of a finding would say of its subject after a change.
type Projected string

const (
	// ProjectedNothing says nothing is told of it: see [Engine.Project].
	ProjectedNothing Projected = "not-projected"
	// ProjectedClear says the check would not fire any more.
	ProjectedClear Projected = "clears"
	// ProjectedFires says the check would still fire.
	ProjectedFires Projected = "still-fires"
)

// Projection is what the checks would say of a subject after a change.
type Projection struct {
	Finding Projected
	// Opens are the titles of the checks that would fire after the change and do not now, sorted, each once. The words
	// are those of the checks' packs.
	Opens []string
}

// Project says what a change of the body of a subject would do to what is said of it: whether the part of a finding's
// check would still fire, and which checks of the type would come to. Only a check of the connection's own plugin that
// reads the body and nothing else can be asked: no fact, which the plugin makes of the object it holds, no clock and no
// binding. A check of a plugin that the type is lent to is judged of what is lent to it, and is not asked. Nothing is said
// of a subject of a sensitive type, or of a change that does not fit the body as it is.
//
// A check that reads the status of the object is not named as one that would fire: a controller writes the status after
// the change, which no dry run shows.
//
// Nothing is recorded, no check is charged for it, and the subject and its body are left as they are.
func (e *Engine) Project(ctx context.Context, subject Subject, checkID string, part *resourcev2.Part, changes []sdkaction.Change) (Projection, error) {
	none := Projection{Finding: ProjectedNothing, Opens: nil}
	if subject.Sensitive || subject.Body == nil || len(changes) == 0 {
		return none, ctx.Err()
	}
	e.mu.Lock()
	c := e.conns[subject.Connection]
	e.mu.Unlock()
	if c == nil {
		return none, ErrNotObserved
	}
	if !e.enter(c, false) {
		return none, ErrClosed
	}
	defer e.leave(c)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(e.ctx, cancel)()
	ts := c.typeState(subject.Type, false)
	if ts == nil {
		return none, nil
	}
	body, err := subject.Body(ctx)
	if err != nil {
		return none, ctx.Err()
	}
	after, fits := changed(body, changes)
	if !fits {
		return none, nil
	}
	w, err := e.sched.acquire(ctx, classEvent, c.conn.ID)
	if err != nil {
		return none, err
	}
	defer e.sched.release(w)
	c.turns.RLock()
	defer c.turns.RUnlock()
	runs, programs := e.projectable(c, ts)
	before, err := e.judgeBody(ctx, w, c, &subject, body, runs, programs, checkID, part)
	if err != nil {
		return none, err
	}
	then, err := e.judgeBody(ctx, w, c, &subject, after, runs, programs, checkID, part)
	if err != nil {
		return none, err
	}
	return compare(runs, before, then, checkID, part), nil
}

// projectable are the checks of a type that can be asked of a changed body, with their programs. A check that is lent the
// type, or runs on it no more, is none of them. c.turns is held.
func (e *Engine) projectable(c *connState, ts *typeState) ([]*checkRun, []typeProgram) {
	all := c.runsFor(ts.typ)
	runs := make([]*checkRun, 0, len(all))
	for _, run := range all {
		if !run.retired.Load() && !run.quarantined.Load() && run.c.NeedsBody() && !run.facts && !run.binds && run.c.Data().Clock == "" {
			runs = append(runs, run)
		}
	}
	ts.mu.Lock()
	defer ts.mu.Unlock()
	// A type that nothing has judged has no schema to compile against.
	if !ts.envRead {
		return nil, nil
	}
	programs := e.programs(c, ts, runs, nil)
	for i := range programs {
		if programs[i].loan != nil || programs[i].unread {
			programs[i].program = nil
		}
	}
	return runs, programs
}

// judgeBody is what each run says of a subject with this body: nothing for one that has no program.
func (e *Engine) judgeBody(
	ctx context.Context, w *worker, c *connState, s *Subject, body resourcev2.Value, runs []*checkRun, programs []typeProgram,
	checkID string, part *resourcev2.Part,
) ([][]eval.Evaluation, error) {
	w.eval.Reset(eval.Subject{
		Source: s, Sensitive: false, Facts: s.Facts, Bindings: nil,
		Body: func(context.Context) (resourcev2.Value, error) { return body, nil },
	})
	defer func() {
		// What the prefilter decided here is no evaluation of the engine's.
		w.eval.TakePrefiltered()
		w.eval.Release()
	}()
	said := make([][]eval.Evaluation, len(runs))
	for i, run := range runs {
		program := programs[i].program
		if program == nil {
			continue
		}
		var fired []resourcev2.Part
		if run.each {
			fired = e.store.Parts(c.conn.ID, s.Key, run.fc.ID)
			// A part that the change takes off the list is then judged clear.
			if part != nil && run.fc.ID == checkID && !slices.ContainsFunc(fired, func(held resourcev2.Part) bool { return comparePart(held, *part) == 0 }) {
				fired = append(fired, *part)
			}
		}
		var err error
		if said[i], _, err = w.eval.Evaluate(ctx, program, eval.Request{Params: run.params, Now: time.Time{}, Fired: fired}, nil); err != nil {
			return nil, err
		}
	}
	return said, nil
}

func compare(runs []*checkRun, before, after [][]eval.Evaluation, checkID string, part *resourcev2.Part) Projection {
	told := Projection{Finding: ProjectedNothing, Opens: nil}
	for i, run := range runs {
		if run.fc.ID == checkID {
			was, held := outcomeOf(before[i], part)
			is, judged := outcomeOf(after[i], part)
			switch {
			// What the body as it is does not show to fire is not shown to stop.
			case !held || was != check.OutcomeFire || !judged:
			case is == check.OutcomeClear:
				told.Finding = ProjectedClear
			case is == check.OutcomeFire:
				told.Finding = ProjectedFires
			}
		}
		for j := range after[i] {
			evaluation := &after[i][j]
			if evaluation.Result.Outcome != check.OutcomeFire || readsStatus(run.c.Data()) {
				continue
			}
			if was, held := outcomeOf(before[i], evaluation.Part); !held || was != check.OutcomeFire {
				told.Opens = append(told.Opens, run.c.Data().Title)
			}
		}
	}
	slices.Sort(told.Opens)
	told.Opens = slices.Compact(told.Opens)
	return told
}

// ofStatus is a read of the status of an object in an expression of a check.
var ofStatus = regexp.MustCompile(`\bself\s*\.\s*body\s*(\.\s*\??\s*status\b|\[\s*\??\s*["']status["']\s*\])`)

// readsStatus says that what a check finds depends on the status of the object: an expression that decides it, or names
// its parts, reads it.
func readsStatus(data check.Check) bool {
	return ofStatus.MatchString(data.When) || data.Each != nil && (ofStatus.MatchString(data.Each.In) || ofStatus.MatchString(data.Each.Key))
}

// outcomeOf is what was said of one part of a subject, nil for the subject as a whole.
func outcomeOf(said []eval.Evaluation, part *resourcev2.Part) (check.Outcome, bool) {
	at := slices.IndexFunc(said, func(e eval.Evaluation) bool { return comparePartOrNone(e.Part, part) == 0 })
	if at < 0 {
		return "", false
	}
	return said[at].Result.Outcome, true
}

// changed is a body after the changes of a dry run. It copies what it changes and nothing else. It is false where a
// change does not fit the body: a path that is not one of it, a value before that is not the one it holds, an add or a
// replace that says no value, and an add to or a removal from a list, whose indexes another change may count otherwise.
func changed(body resourcev2.Value, changes []sdkaction.Change) (resourcev2.Value, bool) {
	for i := range changes {
		var ok bool
		if body, ok = change(body, &changes[i]); !ok {
			return resourcev2.Value{}, false //nolint:exhaustruct // There is no value.
		}
	}
	return body, true
}

func change(body resourcev2.Value, c *sdkaction.Change) (resourcev2.Value, bool) {
	var none resourcev2.Value
	path, rooted := strings.CutPrefix(c.Path, "/")
	if !rooted {
		return none, false
	}
	names := strings.Split(path, "/")
	for i, name := range names {
		names[i] = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
	}
	var after *resourcev2.Value
	if c.Op != sdkaction.ChangeRemove {
		value, ok := valueOf(c.After)
		// The host takes the nulls that a schema refuses out of a body before a check reads it, and not out of a change.
		if !ok || holdsNull(value) {
			return none, false
		}
		after = &value
	}
	var before *resourcev2.Value
	if c.Before != "" {
		value, ok := valueOf(c.Before)
		if !ok {
			return none, false
		}
		before = &value
	}
	return changedAt(body, names, step{op: c.Op, before: before, after: after})
}

func changedAt(at resourcev2.Value, names []string, c step) (resourcev2.Value, bool) {
	switch at.Kind {
	case kindMap:
		return changedMember(at, names[0], names[1:], c)
	case kindList:
		return changedElement(at, names[0], names[1:], c)
	}
	return resourcev2.Value{}, false //nolint:exhaustruct // There is no value.
}

// step is what a change does where its path ends: before is nil where the change says no value before.
type step struct {
	op            sdkaction.ChangeOp
	before, after *resourcev2.Value
}

// stands says the value that is there is the one that the change is of.
func (c step) stands(held resourcev2.Value) bool { return c.before == nil || holds(held, *c.before) }

func changedMember(at resourcev2.Value, name string, rest []string, c step) (resourcev2.Value, bool) {
	var none resourcev2.Value
	held, there := at.Map[name]
	var next resourcev2.Value
	switch {
	case len(rest) > 0:
		var ok bool
		if !there {
			return none, false
		}
		if next, ok = changedAt(held, rest, c); !ok {
			return none, false
		}
	case c.op == sdkaction.ChangeAdd && !there, c.op == sdkaction.ChangeReplace && there && c.stands(held):
		next = *c.after
	case c.op == sdkaction.ChangeRemove && there && c.stands(held):
		at.Map = maps.Clone(at.Map)
		delete(at.Map, name)
		return at, true
	default:
		return none, false
	}
	if at.Map = maps.Clone(at.Map); at.Map == nil {
		at.Map = map[string]resourcev2.Value{}
	}
	at.Map[name] = next
	return at, true
}

// changedElement changes what an element holds, or replaces one: an add or a removal would move the elements that the
// other changes name by their indexes.
func changedElement(at resourcev2.Value, name string, rest []string, c step) (resourcev2.Value, bool) {
	var none, next resourcev2.Value
	i, err := strconv.Atoi(name)
	if err != nil || i < 0 || i >= len(at.List) {
		return none, false
	}
	switch {
	case len(rest) > 0:
		var ok bool
		if next, ok = changedAt(at.List[i], rest, c); !ok {
			return none, false
		}
	case c.op == sdkaction.ChangeReplace && c.stands(at.List[i]):
		next = *c.after
	default:
		return none, false
	}
	at.List = slices.Clone(at.List)
	at.List[i] = next
	return at, true
}

// valueOf is the value that the JSON text of a change says.
func valueOf(text string) (resourcev2.Value, bool) {
	decoder := json.NewDecoder(bytes.NewReader([]byte(text)))
	decoder.UseNumber()
	var native any
	if err := decoder.Decode(&native); err != nil {
		return resourcev2.Value{}, false //nolint:exhaustruct // There is no value.
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return resourcev2.Value{}, false //nolint:exhaustruct // There is no value.
	}
	value, err := resourcev2.ValueFromNative(native)
	return value, err == nil
}

// holdsNull says a value is a null, or has one within.
func holdsNull(v resourcev2.Value) bool {
	switch v.Kind {
	case "null":
		return true
	case kindList:
		return slices.ContainsFunc(v.List, holdsNull)
	case kindMap:
		for _, member := range v.Map {
			if holdsNull(member) {
				return true
			}
		}
	}
	return false
}

// holds says whether a value of a body is what JSON text said, which knows no timestamp and one kind of number.
func holds(held, said resourcev2.Value) bool {
	switch held.Kind {
	case "int64", "uint64", "double":
		a, one := numberOf(held)
		b, other := numberOf(said)
		return one && other && a == b
	case "timestamp":
		if said.Kind != "string" {
			return false
		}
		a, err := time.Parse(time.RFC3339Nano, held.Timestamp)
		b, other := time.Parse(time.RFC3339Nano, said.String)
		return err == nil && other == nil && a.Equal(b)
	case kindList:
		return said.Kind == kindList && slices.EqualFunc(held.List, said.List, holds)
	case kindMap:
		return said.Kind == kindMap && maps.EqualFunc(held.Map, said.Map, holds)
	}
	return held.Kind == said.Kind && held.Bool == said.Bool && held.String == said.String
}

// numberOf is the text of a number, the same for one number whatever it is held as.
func numberOf(v resourcev2.Value) (string, bool) {
	switch v.Kind {
	case "int64":
		return v.Int, true
	case "uint64":
		return v.Uint, true
	case "double":
		return strconv.FormatFloat(v.Double, 'f', -1, 64), true
	}
	return "", false
}
