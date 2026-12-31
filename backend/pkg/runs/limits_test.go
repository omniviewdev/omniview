package runs

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestAFileHasAtMostTheSizeOfAReport(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(full("A", press1)))
	var objects []resourcev2.RunObject
	for i := range 900 {
		objects = append(objects, resourcev2.RunObject{Label: fmt.Sprint(i, strings.Repeat("x", 250))})
	}
	objects[899].Effect = "snap"
	var f File
	for range 3 { // The same look again counts nothing twice.
		f, err = s.Change("A", func(f *File) { f.Objects, f.Complete = objects, true })
		require.NoError(t, err)
		require.Contains(t, f.sideWords(), "And at least 898 more", "3 of them the plugin left out")
	}
	require.Equal(t, "snap", f.Objects[0].Effect, "a declared one is kept before others")
	require.False(t, f.Complete)
	require.NotNil(t, f.Handle)
	raw, err := d.ReadFile(pathOf(f))
	require.NoError(t, err)
	require.LessOrEqual(t, len(raw), resourcev2.MaxReportBytes)

	long := run("B", press2, LaneWrite)
	long.Head.Name = strings.Repeat("x", resourcev2.MaxReportBytes)
	require.Error(t, s.Begin(long))
	require.Equal(t, []string{"A"}, ids(s.Runs("")))
}

func text(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }

func TestNoTextHoldsAValueOfTheInput(t *testing.T) {
	long := strings.Repeat("one word ", 40)
	input := resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name": text("db-1"), "password": text("Hunter2"), "short": text("abc"), "port": {Kind: "int64", Int: "54321"},
		"list":  {Kind: "list", List: []resourcev2.Value{text("in the list"), {Kind: "double", Double: 1234.5}}},
		"quote": text(`pa"ss\word`), "lines": text("first: line of it\nsecond: line of it"), "spaces": text("two  spaces"), "long": text(long),
		"markup": text("<a?>~~ÿb>"), "encoded": text("czNjcjN0LXdvcmQ="), "escaped": text(`\u003ctop\u003e`),
	}}
	values := HeldOf(input, nil, "db-1")
	for held, texts := range map[bool][]string{
		true: {
			`password "Hunter2" is too short`, "hunter2", "port 54321 is taken", "not in the list", "1234.5 GB", `"pa\"ss\\word" is bad`,
			"SHVudGVyMg== is bad", "SHVudGVyMg is bad", "Basic dXNlcjpIdW50ZXIy", "keys/SHVudGVyMg", // Base64 of the password.
			"PGE/Pn5+w79iPg==", "PGE_Pn5-w79iPg", "<a?>~~ÿb>", `\u003ca?\u003e~~\u00ffb\u003e`, `\u0048unter2`,
			"s3cr3t-word is weak", "a <top> value", `in \"quotes\": pa\"ss\\word`,
			"bad: second: line of it", "two spaces", strings.Repeat("y ", 100) + long[:56], strings.Repeat("y ", 125) + long[:5],
		},
		false: {"db-1 is not ready", "abc", "Waiting for a disk", "ZGItMQ is ready", "snapshot-of-a-long-name"},
	} {
		for _, said := range texts {
			f := run("A", press1, LaneWrite)
			f.Waits, f.Warnings, f.Paths = []string{said}, []string{said}, []string{"users[" + said + "]"}
			f.Objects = []resourcev2.RunObject{
				{Label: said, Effect: "snap", Change: "created"}, {Label: said, Reference: reference("s-1")}, {Label: said},
			}
			f.Objects[1].Reference.Address.Type = "volume"
			f.StripInput(values)
			f.StripInput(values) // A second time changes nothing.
			require.Len(t, f.Objects, 3, "never the object")
			labels := []string{f.Objects[0].Label, f.Objects[1].Label, f.Objects[2].Label}
			if held {
				require.Equal(t, []string{"something that the plugin named"}, f.Waits, said)
				require.Empty(t, f.Warnings, said)
				require.Empty(t, f.Paths, said)
				require.Equal(t, []string{"Final snapshot", "volume", "database"}, labels, said)
			} else {
				require.Equal(t, []string{said}, f.Waits)
				require.Equal(t, []string{said}, f.Warnings)
				require.Equal(t, []string{"users[" + said + "]"}, f.Paths)
				require.Equal(t, []string{said, said, said}, labels)
			}
		}
	}
}

func TestTextsAreCleanedWithoutTheInput(t *testing.T) {
	f := run("A", press1, LaneWrite)
	f.Waits, f.Warnings, f.Code = []string{"a \x1b[31mdisk", "token=abcdef1234567890"}, []string{"password=hunter2"}, "not a code: hunter2"
	f.Objects = []resourcev2.RunObject{{Label: "s-1", Change: "hunter2", Effect: "hunter2"}}
	f.StripInput(nil)
	require.Equal(t, []string{"a disk", "something that the plugin named"}, f.Waits)
	require.Empty(t, f.Warnings)
	require.Equal(t, "INTERNAL", f.Code)
	require.Equal(t, []resourcev2.RunObject{{Label: "s-1"}}, f.Objects)

	f.Code = CodeClosed
	f.StripInput(nil)
	require.Equal(t, "INTERNAL", f.Code, "no plugin says that Omniview was closed")
	f.Code, f.EndedBy = CodeClosed, EndedByHost
	f.StripInput(nil)
	require.Equal(t, CodeClosed, f.Code)
}

// A plugin that is not built with the SDK can send any length.
func TestALongHandleLosesNoState(t *testing.T) {
	long := func(f *File) { f.Handle = &Handle{Format: 2, Data: make([]byte, resourcev2.MaxHandleBytes+1)} }
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	first := run("A", press1, LaneWrite)
	long(&first)
	require.NoError(t, s.Begin(first))
	require.NoError(t, s.Begin(full("B", press2)))
	for id, handle := range map[string]*Handle{"A": nil, "B": {Format: 1, Data: []byte("job-42")}} {
		for range 2 {
			_, err = s.Change(id, func(f *File) {
				long(f)
				ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(f)
				f.Reference = reference(strings.Repeat("x", 1000))
			})
			require.NoError(t, err)
		}
		again, _ := d.restart(t, start)
		f, _ := again.Run(id)
		require.Equal(t, "succeeded", f.Outcome)
		require.Equal(t, handle, f.Handle, "the earlier one stays")
		require.Equal(t, "The plugin gave a handle that is too long. It was left out.", f.Warnings[0])
		require.NotContains(t, f.Warnings[1:], f.Warnings[0])
	}
}

// The host compares what it would save with what it has: a look that brings the same long handle again is no news.
func TestALongHandleIsNoNews(t *testing.T) {
	held := HeldOf(text("long"), nil, "")
	f := full("A", press1)
	f.StripInput(held)
	was := f.clone()
	f.TakeHandle(resourcev2.Handle{})
	require.Equal(t, was, f, "an answer without one takes none away")
	long := resourcev2.Handle{Format: 2, Data: make([]byte, resourcev2.MaxHandleBytes+1)}
	f.TakeHandle(long)
	f.StripInput(held)
	require.Equal(t, was.Handle, f.Handle)
	require.Contains(t, f.Warnings, longHandle)
	was = f.clone()
	f.TakeHandle(long)
	f.StripInput(held)
	require.Equal(t, was, f)
	f.TakeHandle(resourcev2.Handle{Format: 3, Data: []byte("job-43")})
	require.Equal(t, &Handle{Format: 3, Data: []byte("job-43")}, f.Handle)
}

func TestALongReferenceLosesNoState(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(full("A", press1)))
	f, err := s.Change("A", func(f *File) {
		ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(f)
		f.Reference = reference("db-1")
		f.Reference.Incarnation = new(strings.Repeat("x", resourcev2.MaxReportBytes))
	})
	require.NoError(t, err)
	require.Equal(t, "succeeded", f.Outcome)
	require.Nil(t, f.Reference)
}

func TestTheHandleIsNowhere(t *testing.T) {
	f := full("A", press1)
	view := ViewOf(f, Now{Up: true, Place: "acct", Authority: "a2"}, "", start)
	for _, printed := range []string{string(encode(t, view)), fmt.Sprintf("%v %+v %#v", f, f, *f.Handle), fmt.Sprintf("%v %x", f.Handle, *f.Handle)} {
		for _, secret := range []string{"job-42", "am9iLTQy", "6a6f62", "[106 111"} {
			require.NotContains(t, printed, secret)
		}
	}
}

func TestANameIsKeptAsItIsAndBounded(t *testing.T) {
	name := func(id string) File {
		f := run("A", press1, LaneWrite)
		f.Head.Name, f.Reference = "", reference(id)
		f.TakeName(nil, nil)
		return f
	}
	require.Equal(t, `a\b`, name(`a\b`).Named)
	long := name(strings.Repeat("ä", 5000))
	require.Len(t, []rune(long.Named), maxText+1)
	require.Len(t, []rune(long.Called()), maxText)
	require.True(t, strings.HasSuffix(long.Called(), "…"), "a person sees that it was cut")
}

// What the plugin left out and what the file has no room for are both told, and a look that says the same counts nothing twice.
func TestAFullFileKeepsWhatThePluginLeftOut(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	var objects []resourcev2.RunObject
	for i := range 900 {
		objects = append(objects, resourcev2.RunObject{Label: fmt.Sprint(i, strings.Repeat("x", 250))})
	}
	for range 3 {
		_, err = s.Change("A", func(f *File) { f.Objects, f.More = objects, 100 })
		require.NoError(t, err)
		s, _ = d.restart(t, start)
		f, changeErr := s.Change("A", func(f *File) { f.Looks++ }) // It brings no object.
		require.NoError(t, changeErr)
		require.Contains(t, f.sideWords(), "And at least 995 more")
	}
}
