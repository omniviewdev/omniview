package desktop_test

import (
	"strconv"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

func demo() problems.Source { return problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"} }

func failed(key, target string) problems.Record {
	return problems.Record{
		Key: "f:" + key, Severity: severity.Error, Label: "It failed", Title: target + " failed.", TargetName: target,
		Subject: problems.Subject{Kind: problems.SubjectResource, Plugin: "demo", Connection: "c1", AddressKey: target},
	}
}

func TestAWindowSeesACauseAndWhatIsUnderIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		records := []problems.Record{failed("head", "node-7"), failed("a", "web-a"), failed("b", "web-b")}
		r.registry.Publish(demo(), records, nil)
		first, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		require.Len(t, first.Rows, 3)

		to := func(key string) problems.Ref { return problems.Ref{Source: demo(), Key: key} }
		missing := &problems.Thing{Key: "shop/pw", TypeName: "Setting", Name: "pw", State: "missing", Plugin: "demo", Connection: "c1"}
		r.registry.Link(demo(), []problems.Link{
			{To: to("f:a"), From: to("f:head"), Kind: problems.LinkCauses, Reason: "it runs on it"},
			{To: to("f:b"), From: to("f:head"), Kind: problems.LinkCauses, Reason: "it runs on it"},
		}, map[string]int{"the type is denied": 40})

		// A window that does not ask for causes has every problem as a row, as it did.
		plain, err := r.service.Search(t.Context(), `{"fold":true}`)
		require.NoError(t, err)
		require.Len(t, plain.Rows, 3)
		assert.Equal(t, 3, plain.Open)
		assert.Zero(t, plain.UnderTotal)

		// The list on screen is as of its first answer: nothing moves.
		asOf := `,"asOf":` + strconv.FormatUint(first.Revision, 10) + `}`
		late, err := r.service.Search(t.Context(), `{"fold":true,"causes":true`+asOf)
		require.NoError(t, err)
		require.Len(t, late.Rows, 3)
		assert.Equal(t, 1, late.Open)
		assert.Equal(t, []desktop.NotRead{{Reason: "the type is denied", Problems: 40}}, late.CausesNotRead)

		now, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		require.Len(t, now.Rows, 1)
		head := now.Rows[0]
		assert.Equal(t, 2, head.Under)
		assert.Equal(t, 2, now.UnderTotal)
		searched, err := r.service.Search(t.Context(), `{"fold":true,"causes":true,"query":"web-a"}`)
		require.NoError(t, err)
		assert.Equal(t, 2, searched.OpenUnder, "what is under a head is of the whole list, whatever is searched for")
		assert.Equal(t, 1, now.Total)
		assert.Zero(t, head.Members)

		inside, err := r.service.Search(t.Context(), `{"fold":true,"group":"`+head.Group+`"}`)
		require.NoError(t, err)
		require.Len(t, inside.Rows, 2)
		assert.Equal(t, &desktop.RowCause{ID: head.ID, Name: "node-7", Label: "It failed", Reason: "it runs on it"}, inside.Rows[0].Cause)

		got, err := r.service.Get(t.Context(), `{"id":"`+inside.Rows[0].ID+`"}`)
		require.NoError(t, err)
		assert.Equal(t, head.ID, got.Cause.ID)
		of, err := r.service.ForSubject(t.Context(), `{"plugin":"demo","connection":"c1","addressKey":"node-7"}`)
		require.NoError(t, err)
		require.Len(t, of.Rows, 1)
		assert.Equal(t, 2, of.Rows[0].Under)
		assert.Equal(t, head.Group, of.Rows[0].Group)

		// A cause that is no problem has no problem to get.
		r.registry.Link(demo(), []problems.Link{
			{To: to("f:a"), Thing: missing, Kind: problems.LinkCauses}, {To: to("f:b"), Thing: missing, Kind: problems.LinkCauses},
		}, nil)
		things, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		require.Len(t, things.Rows, 2)
		var thing desktop.Row
		for _, row := range things.Rows {
			if row.Thing != nil {
				thing = row
			}
		}
		assert.Equal(t, &desktop.RowThing{TypeName: "Setting", State: "missing"}, thing.Thing)
		assert.Equal(t, "pw", thing.TargetName)
		assert.Equal(t, 2, thing.Under)
		assert.Empty(t, things.CausesNotRead)
		_, err = r.service.Get(t.Context(), `{"id":"`+thing.ID+`"}`)
		require.Error(t, err)

		// What a connection that is not connected linked and could not read is in no answer.
		r.host.mu.Lock()
		r.host.connected = false
		r.host.mu.Unlock()
		r.registry.Link(demo(), nil, map[string]int{"secret reason": 1})
		gone, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		assert.Empty(t, gone.Rows)
		assert.Empty(t, gone.CausesNotRead)
	})
}

// A row that came while the list was open was on screen too: a cause that is linked later moves it no more than one of
// the first answer. What was under the cause when it was first listed goes under it.
func TestARowThatCameLaterStaysWhenItsCauseArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		head := failed("head", "node-7")
		r.registry.Publish(demo(), []problems.Record{head}, nil)
		first, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		asOf := `{"fold":true,"causes":true,"asOf":` + strconv.FormatUint(first.Revision, 10) + `}`
		drawn := func() []string {
			answer, listErr := r.service.Search(t.Context(), asOf)
			require.NoError(t, listErr)
			var out []string
			for _, row := range answer.Rows {
				out = append(out, row.TargetName+" "+strconv.Itoa(row.Under))
			}
			return out
		}

		records := []problems.Record{head, failed("a", "web-a"), failed("b", "web-b")}
		r.registry.Publish(demo(), records, nil)
		require.Equal(t, []string{"node-7 0", "web-a 0", "web-b 0"}, drawn())

		to := func(key string) problems.Ref { return problems.Ref{Source: demo(), Key: key} }
		under := func(keys ...string) []problems.Link {
			var out []problems.Link
			for _, key := range keys {
				out = append(out, problems.Link{To: to(key), From: to("f:head"), Kind: problems.LinkCauses})
			}
			return out
		}
		r.registry.Link(demo(), under("f:a", "f:b"), nil)
		assert.Equal(t, []string{"node-7 0", "web-a 0", "web-b 0"}, drawn())

		r.registry.Publish(demo(), append(records, failed("c", "web-c")), nil)
		r.registry.Link(demo(), under("f:a", "f:b", "f:c"), nil)
		assert.Equal(t, []string{"node-7 1", "web-a 0", "web-b 0"}, drawn())
	})
}

func TestARowSaysThatItIsPartOfItsOwnerAndNotBecauseOfIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(demo(), []problems.Record{failed("owner", "web"), failed("a", "web-a")}, nil)
		to := func(key string) problems.Ref { return problems.Ref{Source: demo(), Key: key} }
		r.registry.Link(demo(), []problems.Link{{To: to("f:a"), From: to("f:owner"), Kind: problems.LinkPartOf}}, nil)

		of, err := r.service.ForSubject(t.Context(), `{"plugin":"demo","connection":"c1","addressKey":"web-a"}`)
		require.NoError(t, err)
		require.Len(t, of.Rows, 1)
		require.NotNil(t, of.Rows[0].Cause)
		assert.True(t, of.Rows[0].Cause.Part)
	})
}

// A row that came later and heads a cause of its own stays too, with what is under it.
func TestAHeadThatCameLaterStaysWhenItsOwnCauseArrives(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(demo(), []problems.Record{failed("first", "first")}, nil)
		first, err := r.service.Search(t.Context(), `{"fold":true,"causes":true}`)
		require.NoError(t, err)
		asOf := `{"fold":true,"causes":true,"asOf":` + strconv.FormatUint(first.Revision, 10) + `}`
		drawn := func() map[string]int {
			answer, listErr := r.service.Search(t.Context(), asOf)
			require.NoError(t, listErr)
			out := map[string]int{}
			for _, row := range answer.Rows {
				out[row.TargetName] = row.Under
			}
			return out
		}
		to := func(key string) problems.Ref { return problems.Ref{Source: demo(), Key: key} }
		late := []problems.Record{failed("first", "first"), failed("b", "b-late"), failed("u", "under-b")}
		r.registry.Publish(demo(), late, nil)
		r.registry.Link(demo(), []problems.Link{{To: to("f:u"), From: to("f:b"), Kind: problems.LinkCauses}}, nil)
		require.Equal(t, map[string]int{"first": 0, "b-late": 1}, drawn())

		r.registry.Publish(demo(), append(late, failed("z", "z-top")), nil)
		r.registry.Link(demo(), []problems.Link{
			{To: to("f:u"), From: to("f:b"), Kind: problems.LinkCauses}, {To: to("f:b"), From: to("f:z"), Kind: problems.LinkCauses},
		}, nil)

		got := drawn()
		assert.Equal(t, 1, got["b-late"])
		assert.Equal(t, 0, got["z-top"])
	})
}
