package organization

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// Three writers and a plugin do whatever they like, with retries and undos. The file must open afterwards and be what the readers saw, no id may be
// made twice, and no change may take away what another one needs. (The program of 41-ATTACK-RUNNER.md, over the real store.)
func TestWhateverIsDoneTheFileOpensAndIsWhatReadersSaw(t *testing.T) {
	stores := 6
	if testing.Short() {
		stores = 1
	}
	for seed := range stores {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			r := newRig(t)
			r.must("ann", word("prod", "Production", true), word("dev", "Development", false))
			var writers sync.WaitGroup
			for w := range 3 {
				writers.Go(func() { write(t, r, rand.New(rand.NewPCG(uint64(seed), uint64(w))), fmt.Sprint("w", w)) })
			}
			writers.Go(func() { list(r, rand.New(rand.NewPCG(uint64(seed), 99))) })
			writers.Wait()
			r.Close()
			seen := asRead(t, r.doc())
			assert.Equal(t, seen, string(r.read(FileName)))
			r.start()
			assert.Equal(t, StateSound, r.Opening().State)
			assert.Equal(t, seen, asRead(t, r.doc()))
		})
	}
}

func list(r *rig, random *rand.Rand) {
	for range 60 {
		var listed []Listed
		for i := range 6 {
			if random.IntN(3) > 0 {
				listed = append(listed, Listed{Connection: fmt.Sprint("c", i), Target: fmt.Sprint("t", random.IntN(4))})
			}
		}
		r.Listed("acme", listed)
		r.SystemSeen("acme", fmt.Sprint("c", random.IntN(6)), []link.ConnectionKey{cluster(fmt.Sprint("u", random.IntN(3)))})
	}
}

func write(t *testing.T, r *rig, random *rand.Rand, name string) {
	var made []Change
	var revisions []uint64
	for i := range 80 {
		if len(revisions) > 0 && random.IntN(5) == 0 {
			_, err := r.Undo(as(Actor(name)), fmt.Sprint(name, "-undo-", i), revisions[random.IntN(len(revisions))])
			refused(t, err)
			continue
		}
		change := Change{Operation: fmt.Sprint(name, "-", i), Seen: r.Snapshot().Revision(), Steps: anySteps(r.Snapshot().doc, random)}
		result, err := r.Change(as(Actor(name)), change)
		refused(t, err)
		if err != nil || len(result.Conflicts) != 0 {
			continue
		}
		made, revisions = append(made, change), append(revisions, result.Revision)
		again := random.IntN(len(made))
		result, err = r.Change(as(Actor(name)), made[again])
		if assert.NoError(t, err) {
			assert.True(t, result.Again)
			assert.Equal(t, revisions[again], result.Revision)
		}
	}
}

func refused(t *testing.T, err error) {
	if err != nil {
		_, sentence := errors.AsType[RefusalError](err)
		assert.True(t, sentence, "%v", err)
		assert.NotErrorIs(t, err, errUsed, "only the last check found what a step should have refused")
	}
}

func anySteps(d *document, random *rand.Rand) []Step {
	steps := make([]Step, 1+random.IntN(3))
	for i := range steps {
		steps[i] = anyStep(d, random)
	}
	return steps
}

func anyStep(d *document, random *rand.Rand) Step {
	connection := fmt.Sprint("c", random.IntN(6))
	group := fmt.Sprint("g", random.IntN(4))
	id := d.at[*at(connection)]
	was := func(field string) *uint64 {
		marks := d.Marks[rowKey[ThingID]{ID: id, Source: Person}]
		return new(marks.field(field).stamp().Rev)
	}
	switch random.IntN(12) {
	case 0, 1:
		return Step{Do: Set, At: at(connection), Field: "environment", Value: raw([]string{"prod", "dev"}[random.IntN(2)]), Was: was("environment")}
	case 2:
		return Step{Do: Clear, At: at(connection), Field: "environment", Was: was("environment")}
	case 3:
		return Step{Do: Set, At: at(connection), Field: "favourite", Value: raw(true), Was: was("favourite")}
	case 4:
		return Step{Do: AddTag, At: at(connection), Value: raw(fmt.Sprint("tag", random.IntN(3)))}
	case 5:
		return Step{Do: DropTag, At: at(connection), Value: raw(fmt.Sprint("tag", random.IntN(3)))}
	case 6:
		return Step{Do: CreateGroup, Group: group, Value: raw(map[string]any{"name": group, "folder": true})}
	case 7:
		return Step{Do: DeleteGroup, Group: group}
	case 8:
		return Step{Do: []Verb{AddMember, KeepOut, DropMember}[random.IntN(3)], Group: group, At: at(connection)}
	case 9:
		return Step{Do: PutView, View: fmt.Sprint("v", random.IntN(3)), Was: new(uint64(0)), Value: raw(ViewValue{Name: "x", Group: group})}
	case 10:
		others := slices.Collect(func(yield func(string) bool) {
			for other := range d.Groups {
				if !yield(other.ID) {
					return
				}
			}
		})
		return Step{Do: Move, Group: group, Beside: append(others, "none")[random.IntN(len(others)+1)], Value: raw("before")}
	default:
		return Step{Do: Set, At: at(connection), Field: "note", Value: raw(fmt.Sprint("note ", random.IntN(1000))), Was: was("note")}
	}
}

// Whatever a plugin lists and a person says, the next start reads what was saved.
func TestWhateverIsListedOrChangedIsReadAgain(t *testing.T) {
	texts := []string{"", "c", "a/b", "/", "\xff", "\x00", "é", "\u2028", "~0", "~1", "\"", " ", strings.Repeat("x", maxGivenBytes+1)}
	random := rand.New(rand.NewPCG(3, 3))
	text := func() string { return texts[random.IntN(len(texts))] }
	for range 60 {
		r := newRig(t)
		for range 8 {
			listed := make([]Listed, random.IntN(5))
			for i := range listed {
				listed[i] = Listed{Connection: text(), Name: text(), Former: []string{text()}, Target: text(), Keys: []link.ConnectionKey{{Kind: text(), Value: text()}, origin(text())}}
			}
			r.version = text()
			plugin := text()
			r.Listed(plugin, listed)
			r.SystemSeen(plugin, text(), []link.ConnectionKey{{Kind: text(), Value: text()}})
			step := []Step{
				{Do: AddTag, At: &AddressKey{Plugin: text(), Connection: text()}, Value: raw(texts[5+random.IntN(7)])},
				{Do: CreateGroup, Group: text(), Value: raw(map[string]any{"name": "x"})},
				{Do: PutWord, Field: text(), Value: raw(map[string]any{"label": "x"}), Was: new(uint64(0))},
				{Do: PutLink, At: at("c"), Field: text(), Value: raw(map[string]string{"title": "x", "address": "https://x"})},
			}[random.IntN(4)]
			_, _ = r.Change(as(Actor(text())), Change{Operation: text(), Seen: r.Snapshot().Revision(), Steps: []Step{step}})
		}
		r.Close()
		if r.Snapshot().Revision() == 0 {
			continue
		}
		saw := asRead(t, r.doc())
		r.start()
		require.Equal(t, StateSound, r.Opening().State)
		require.Equal(t, saw, asRead(t, r.doc()))
		r.Close()
	}
}

func TestAFullFuzzedStoreHasNoOrphans(t *testing.T) {
	d := emptyDocument()
	require.NoError(t, d.validate())
	d.Members[memberKey{Group: "g", Thing: "c_x", Source: Person}] = Member{}
	require.ErrorIs(t, d.validate(), errDangling)
}
