package runs

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/appstate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestARunIsTheSameAfterARestart(t *testing.T) {
	root := appstate.NewTestService(t).RootDir()
	s, err := Open(root)
	require.NoError(t, err)
	want := full("A", press1)
	require.NoError(t, s.Begin(want))
	want.Format = 1

	info, err := root.Stat(pathOf(want))
	require.NoError(t, err)
	require.Equal(t, fs.FileMode(0o600), info.Mode().Perm())
	for _, dir := range []string{folderName, folderName + "/" + hash("store")} {
		info, err = root.Stat(dir)
		require.NoError(t, err)
		require.Equal(t, fs.FileMode(0o700), info.Mode().Perm())
	}

	s, err = Open(root)
	require.NoError(t, err)
	got, ok := s.Run("A")
	require.True(t, ok)
	want.Paused = PausedRestart
	require.Equal(t, want, got)
}

// The folder and the key are on the disk before the caller may send.
func TestBeginSyncsItsFolderBeforeItAnswers(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.Empty(t, d.names(t), "a start alone writes nothing")
	f := run("A", press1, LaneWrite)
	require.NoError(t, s.Begin(f))
	home, file := folderName+"/"+hash("store"), pathOf(f)
	require.Equal(t, []string{
		"create runs.key", "write runs.key", "rename runs.key", "sync .",
		"mkdir " + home, "sync .", "sync runs", "create " + file, "write " + file, "rename " + file, "sync " + home,
	}, d.steps)
}

func TestTheSamePressIsTheSameRun(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	var all sync.WaitGroup
	var mu sync.Mutex
	begun := 0
	for _, id := range []string{"A", "B", "C", "D"} {
		all.Go(func() {
			if s.Begin(run(id, press1, LaneWrite)) == nil {
				mu.Lock()
				defer mu.Unlock()
				begun++
			}
		})
	}
	all.Wait()
	require.Equal(t, 1, begun)
	s, _ = d.restart(t, start)
	require.ErrorIs(t, s.Begin(run("E", press1, LaneWrite)), ErrKnown)

	other := run("F", press1, LaneWrite)
	other.By = "agent:one"
	require.NoError(t, s.Begin(other), "another caller has presses of its own")
	other = run("G", press1, LaneWrite)
	other.Plugin = "second"
	require.NoError(t, s.Begin(other), "and so has another plugin")
}

func TestAPressWithOtherContentIsRefused(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	content := func() Asked {
		return Asked{
			Connection: "one", Provider: "p", Type: "database", Name: "db-1", Scope: run("", "", "").Head.Target.Scope,
			Object: resourcev2.Value{Kind: "string", String: "hunter2"},
		}
	}
	first := s.Asked(content())
	require.Len(t, first, 64)
	require.Equal(t, first, s.Asked(content()))
	others := map[string]func(*Asked){
		"connection": func(a *Asked) { a.Connection = "two" },
		"provider":   func(a *Asked) { a.Provider = "q" },
		"type":       func(a *Asked) { a.Type = "table" },
		"name":       func(a *Asked) { a.Name = "db-2" },
		"scope":      func(a *Asked) { a.Scope = resourcev2.QueryScope{} },
		"object":     func(a *Asked) { a.Object.String = "hunter3" },
	}
	for name, change := range others {
		a := content()
		change(&a)
		require.NotEqual(t, first, s.Asked(a), name)
	}
	bad := content()
	bad.Object = resourcev2.Value{Kind: "no such kind"}
	require.Empty(t, s.Asked(bad))
	f := run("A", press1, LaneMutate)
	f.Asked = s.Asked(bad)
	require.Error(t, s.Begin(f), "a content that cannot be compared")

	f.Asked = first
	require.NoError(t, s.Begin(f))
	s, _ = d.restart(t, start)
	known, ok := s.Press("store", ByPerson, press1)
	require.True(t, ok)
	require.Equal(t, s.Asked(content()), known.File.Asked)

	require.NoError(t, os.Remove(d.at(keyName)))
	s, _ = d.restart(t, start)
	known, ok = s.Press("store", ByPerson, press1)
	require.True(t, ok)
	require.Equal(t, "A", known.File.RunID, "the answer still names the first run")
	require.NotEqual(t, s.Asked(content()), known.File.Asked)
}

// Each member that a later version could add, at each depth, and what else is no file of this version.
func TestAFileOfALaterVersionIsLeftAlone(t *testing.T) {
	inside := func(m map[string]any, path ...string) map[string]any {
		for _, name := range path {
			next := m[name]
			if list, ok := next.([]any); ok {
				next = list[0]
			}
			var ok bool
			m, ok = next.(map[string]any)
			require.True(t, ok, name)
		}
		return m
	}
	changes := map[string]func(map[string]any){
		"format": func(m map[string]any) { m["format"] = 2 },
		"lane":   func(m map[string]any) { m["lane"] = "batch" },
		"verb":   func(m map[string]any) { inside(m, "head")["verb"] = "update" },
		"case":   func(m map[string]any) { m["Usable"] = true },
	}
	for _, path := range [][]string{
		{}, {"head"}, {"head", "route"}, {"head", "target"}, {"head", "target", "scope"}, {"effects"}, {"objects"},
		{"objects", "reference"}, {"objects", "reference", "address"}, {"objects", "reference", "address", "scope"},
		{"reference"}, {"reference", "address"}, {"handle"},
	} {
		changes["member in "+strings.Join(path, ".")] = func(m map[string]any) { inside(m, path...)["later"] = "x" }
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			f := full("A", press1)
			f.Format = 1
			m := object(t, encode(t, f))
			change(m)
			raw := encode(t, m)
			d.put(t, pathOf(f), raw)
			s, now := d.restart(t, start)

			require.Empty(t, s.Runs(""))
			_, err := s.Change("A", func(f *File) { f.Looks++ })
			require.ErrorIs(t, err, ErrNoRun)
			require.ErrorIs(t, s.Begin(run("B", press1, LaneWrite)), ErrKnown)
			known, ok := s.Press("store", ByPerson, press1)
			require.True(t, ok)
			require.True(t, known.Later)
			require.Equal(t, Newer{ID: pressName(ByPerson, press1), RunID: "A", By: ByPerson, Connection: "one", Type: "database", Name: "db-1", Warns: true}, known.Newer)
			require.Equal(t, []Newer{known.Newer}, s.Newer("store"))
			require.False(t, s.Unreadable("store"), "it warns by its type and name")
			require.Empty(t, s.Expire(start.AddDate(9, 0, 0)))
			require.False(t, s.Newer("store")[0].Warns)
			require.Empty(t, now.steps)
			left, err := d.ReadFile(pathOf(f))
			require.NoError(t, err)
			require.Equal(t, raw, left)

			view := ViewOfNewer(known.Newer)
			require.Equal(t, "Made by a newer Omniview", view.Words)
			require.JSONEq(t, `{"id":"A","name":"db-1","open":false,"effect":"unknown","words":"Made by a newer Omniview","can":[]}`, string(encode(t, view)))
			require.NoError(t, s.Forget("store"))
			require.Empty(t, d.names(t), "an uninstall removes it whole")
			require.ErrorIs(t, s.Begin(run("B", press1, LaneWrite)), ErrKnown)
		})
	}
}

func TestAPressOfAnUnreadableFileIsNotSentAgain(t *testing.T) {
	whole := encode(t, func() File { f := full("A", press1); f.Format = 1; return f }())
	for name, raw := range map[string][]byte{
		"empty": {}, "zeros": make([]byte, 64), "cut": whole[:len(whole)/2], "two documents": append(slices.Clone(whole), whole...),
		"no format": []byte(`{}`), "another plugin": []byte(strings.Replace(string(whole), `"plugin":"store"`, `"plugin":"other"`, 1)),
		"another press": []byte(strings.Replace(string(whole), press1, press2, 1)),
	} {
		t.Run(name, func(t *testing.T) {
			d := newDisk(t)
			path := pathOf(run("A", press1, LaneWrite))
			d.put(t, path, raw)
			s, now := d.restart(t, start)
			known, ok := s.Press("store", ByPerson, press1)
			require.True(t, ok)
			require.True(t, known.Unreadable)
			require.ErrorIs(t, s.Begin(run("B", press1, LaneWrite)), ErrKnown)
			require.Empty(t, s.Runs(""))
			s.Expire(start.AddDate(9, 0, 0))
			require.Empty(t, now.steps)
			left, err := d.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, raw, left)
		})
	}
}

// An uninstall needs no key, and no file of another plugin.
func TestForgetNeedsOnlyTheFolderOfThePlugin(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(full("A", press1)))
	s, err = open(closedFolder{d, keyName}, start)
	require.Error(t, err)
	require.NoError(t, s.Forget("another"))
	require.NoError(t, s.Forget("store"))
	s, _ = d.restart(t, start)
	a, _ := s.Run("A")
	require.True(t, a.Forgotten())
	require.Nil(t, a.Handle)

	s, err = open(closedFolder{d, folderName + "/" + hash("store")}, start)
	require.NoError(t, err)
	require.NoError(t, s.Forget("another"))
	require.ErrorIs(t, s.Forget("store"), fs.ErrPermission)

	s, err = open(closedFolder{d, folderName}, start)
	require.Error(t, err)
	require.ErrorIs(t, s.Forget("another"), fs.ErrPermission, "nobody knows what it has")
}

type closedFolder struct {
	*disk
	name string
}

func (c closedFolder) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == c.name {
		return nil, fs.ErrPermission
	}
	return c.disk.ReadDir(name)
}

func (c closedFolder) ReadFile(name string) ([]byte, error) {
	if name == c.name {
		return nil, fs.ErrPermission
	}
	return c.disk.ReadFile(name)
}

func TestAClosedFolderTakesNoCreate(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	for _, name := range []string{folderName, keyName} {
		s, err = open(closedFolder{d, name}, start)
		require.ErrorIs(t, err, fs.ErrPermission, name)
		require.ErrorIs(t, s.Ready("other"), fs.ErrPermission)
		require.ErrorIs(t, s.Begin(run("B", press2, LaneWrite)), fs.ErrPermission)
	}
	s, err = open(closedFolder{d, folderName + "/" + hash("store")}, start)
	require.NoError(t, err)
	require.ErrorIs(t, s.Ready("store"), fs.ErrPermission)
	require.ErrorIs(t, s.Begin(run("B", press2, LaneWrite)), fs.ErrPermission)
	require.ErrorIs(t, s.Forget("store"), fs.ErrPermission)
	other := run("C", press1, LaneWrite)
	other.Plugin = "other"
	require.NoError(t, s.Begin(other), "the folder of one plugin closes no other")
}

func TestAnUnreadableFileWarnsTheNextQuestion(t *testing.T) {
	d := newDisk(t)
	path := pathOf(run("A", press1, LaneWrite))
	d.put(t, path, []byte("broken"))
	require.NoError(t, os.Chtimes(d.at(path), start, start))
	const day = 24 * time.Hour

	s, _ := d.restart(t, start.Add(30*day))
	require.True(t, s.Unreadable("store"))
	require.False(t, s.Unreadable("other"))
	s.Expire(start.Add(30*day + time.Second))
	require.False(t, s.Unreadable("store"))
	s, _ = d.restart(t, start.Add(30*day+time.Second))
	require.False(t, s.Unreadable("store"))

	s, now := d.restart(t, start)
	now.before = failAt("rename", syscall.ENOSPC)
	require.Error(t, s.Dismiss("store"))
	require.True(t, s.Unreadable("store"), "a dismissal that is not saved would come back")
	now.before = nil
	require.NoError(t, s.Dismiss("store"))
	require.False(t, s.Unreadable("store"))
	s, _ = d.restart(t, start)
	require.False(t, s.Unreadable("store"))
	require.ErrorIs(t, s.Begin(run("B", press1, LaneWrite)), ErrKnown, "the press stays known")

	d.put(t, pathOf(run("B", press2, LaneWrite)), []byte("broken"))
	s, _ = d.restart(t, start)
	require.True(t, s.Unreadable("store"), "another file warns again")
}

func TestAnUnreadableFileIsShownUntilAPersonDismissesIt(t *testing.T) {
	d := newDisk(t)
	id := func(press string) string { return pressName(ByPerson, press) }
	d.put(t, pathOf(run("A", press1, LaneWrite)), []byte("broken"))
	d.put(t, pathOf(run("B", press2, LaneWrite)), []byte(`{"format":1,"lane":"batch","plugin":"store"}`))
	third := run("C", "third", LaneWrite)
	third.Plugin = "other"
	d.put(t, pathOf(third), []byte("broken"))
	s, _ := d.restart(t, start)
	broken, batch := Unread{ID: id(press1)}, Unread{ID: id(press2), Newer: true}
	require.ElementsMatch(t, []Unread{broken, batch}, s.Unread("store"))
	require.JSONEq(t, `{"id":"`+id(press1)+`","open":false,"effect":"unknown","words":"A write that Omniview cannot read","can":["dismiss"]}`,
		string(encode(t, ViewOfUnread(broken))))
	require.Equal(t, "Made by a newer Omniview", ViewOfUnread(batch).Words)

	for _, wrong := range []string{"", "../x", id("nothing"), id("third")} {
		require.ErrorIs(t, s.DismissOne("store", wrong), ErrNoRun)
	}
	require.Len(t, s.Unread("store"), 2)
	require.NoError(t, s.DismissOne("store", id(press1)))
	require.Equal(t, []Unread{batch}, s.Unread("store"))
	s, _ = d.restart(t, start)
	require.Equal(t, []Unread{batch}, s.Unread("store"))
	require.NoError(t, s.DismissOne("store", id(press2)))
	s, _ = d.restart(t, start)
	require.Empty(t, s.Unread("store"), "the second dismissal keeps the first")
	require.Len(t, s.Unread("other"), 1)
	require.ErrorIs(t, s.Begin(run("D", press1, LaneWrite)), ErrKnown, "the press stays known")
}

// A later file that does not say what it made warns like one that cannot be read. The files of a batch are of this kind.
func TestALaterFileWithoutATypeWarnsEachQuestion(t *testing.T) {
	d := newDisk(t)
	d.put(t, pathOf(run("A", press1, LaneWrite)), []byte(`{"format":1,"lane":"batch","runId":"A","plugin":"store","members":[]}`))
	d.put(t, folderName+"/"+hash("store")+"/"+hash("x")+".log", []byte("{}\n"))
	s, now := d.restart(t, start)
	require.True(t, s.Unreadable("store"))
	require.Equal(t, []Newer{{ID: pressName(ByPerson, press1), RunID: "A"}}, s.Newer("store"))
	require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
	require.NotContains(t, strings.Join(now.steps, "\n"), ".log")
}

// It warns the questions of its type, so it can be dismissed there. DismissOne takes its ID then, as that of an Unread.
func TestANewerFileWithoutANameCanBeDismissed(t *testing.T) {
	d := newDisk(t)
	file := func(id, press, name string) {
		d.put(t, pathOf(run("", press, LaneWrite)), []byte(`{"format":2,`+id+`"plugin":"store",`+
			`"head":{"route":{"connection":"one"},"target":{"type":"database"}`+name+`}}`))
	}
	file(`"runId":"A",`, press1, `,"name":{"text":"db-1"}`)
	file("", press2, "")
	file(`"runId":"C",`, "third", `,"name":"db-3"`)
	s, _ := d.restart(t, start)
	views := func() map[string][]string {
		out := map[string][]string{}
		for _, n := range s.Newer("store") {
			view := ViewOfNewer(n)
			out[view.ID] = view.Can
		}
		return out
	}
	first, second := pressName(ByPerson, press1), pressName(ByPerson, press2)
	require.Equal(t, map[string][]string{first: {CanDismiss}, second: {CanDismiss}, "C": {}}, views())
	require.Empty(t, s.Unread("store"), "it warns no other type")
	require.NoError(t, s.DismissOne("store", first))
	require.Equal(t, map[string][]string{"A": {}, second: {CanDismiss}, "C": {}}, views())
	require.NoError(t, s.DismissOne("store", second))
	require.Error(t, s.DismissOne("other", first))
	s, _ = d.restart(t, start)
	require.Equal(t, map[string][]string{"A": {}, second: {}, "C": {}}, views())
}

func TestAnEndedRunCanBeDismissed(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	require.ErrorIs(t, s.DismissOne("store", "A"), ErrOpen)
	_, err = s.Change("A", func(f *File) { f.Dismissed = true })
	require.NoError(t, err)
	a, _ := s.Run("A")
	require.False(t, a.Dismissed, "never an open one")

	_, err = s.Change("A", ended(resourcev2.Unknown, resourcev2.EffectUnknown, start))
	require.NoError(t, err)
	require.ErrorIs(t, s.DismissOne("other", "A"), ErrNoRun)
	require.NoError(t, s.DismissOne("store", "A"))
	s, _ = d.restart(t, start)
	a, ok := s.Run("A")
	require.True(t, ok)
	require.True(t, a.Dismissed)
	require.Equal(t, []string{"A"}, ids(s.Runs("store")), "Activity and the next question still have it")
	require.ErrorIs(t, s.Begin(run("B", press1, LaneWrite)), ErrKnown, "the press stays known")

	a, err = s.Change("A", func(f *File) { f.Looks++ })
	require.NoError(t, err)
	require.True(t, a.Dismissed, "a look without another end")
	a, err = s.Change("A", ended(resourcev2.Succeeded, resourcev2.EffectAll, start))
	require.NoError(t, err)
	require.False(t, a.Dismissed, "another end is news")
	require.NoError(t, s.DismissOne("store", "A"))
	a, err = s.Change("A", func(f *File) { f.Open = true })
	require.NoError(t, err)
	require.False(t, a.Dismissed, "it goes on")
}

func TestADismissedRunComesBackForANewCost(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	f := run("A", press1, LaneWrite)
	f.Effects = append(f.Effects, resourcev2.SideEffect{ID: "log", Does: "creates", Label: "Log", Costs: resourcev2.No})
	require.NoError(t, s.Begin(f))
	_, err = s.Change("A", ended(resourcev2.Succeeded, resourcev2.EffectAll, start))
	require.NoError(t, err)
	require.NoError(t, s.DismissOne("store", "A"))
	for _, look := range []struct {
		name  string
		sees  resourcev2.RunObject
		comes bool
	}{
		{"one that nobody declared", resourcev2.RunObject{Label: "x"}, false},
		{"one that costs nothing", resourcev2.RunObject{Label: "l", Effect: "log"}, false},
		{"the first that costs", resourcev2.RunObject{Label: "s-1", Effect: "snap"}, true},
		{"another that costs", resourcev2.RunObject{Label: "s-2", Effect: "snap"}, true},
	} {
		s, _ = d.restart(t, start)
		a, changeErr := s.Change("A", func(f *File) { f.Objects = append(f.Objects, look.sees) })
		require.NoError(t, changeErr)
		require.Equal(t, look.comes, !a.Dismissed, look.name)
		require.NoError(t, s.DismissOne("store", "A"))
		a, err = s.Change("A", func(f *File) {
			f.Looks++
			f.Objects[len(f.Objects)-1].Label, f.Objects[len(f.Objects)-1].Reference = "known by its reference now", reference("s")
		})
		require.NoError(t, err)
		require.True(t, a.Dismissed, "the same objects again: "+look.name)
	}
}

func TestADismissedRunComesBackWhenMoreWasMade(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	_, err = s.Change("A", ended(resourcev2.Failed, resourcev2.EffectNone, start))
	require.NoError(t, err)
	for _, look := range []struct {
		effect resourcev2.Effect
		comes  bool
	}{{resourcev2.EffectNone, false}, {resourcev2.EffectSome, true}, {resourcev2.EffectSome, false}, {resourcev2.EffectAll, true}} {
		require.NoError(t, s.DismissOne("store", "A"))
		a, changeErr := s.Change("A", func(f *File) { f.Looks++; f.Effect = string(look.effect) })
		require.NoError(t, changeErr)
		require.Equal(t, look.comes, !a.Dismissed, look.effect)
	}
}

func TestARestartEndsWhatNobodyCanFollow(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneMutate)))
	require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
	later := start.Add(time.Hour)
	for range 2 {
		s, _ = d.restart(t, later)
		a, _ := s.Run("A")
		require.Equal(t, start.Add(time.Hour).UnixMilli(), a.Ended, "a second start moves no end")
		require.Equal(t, "Omniview was closed. It may have been created", ViewOf(withoutEffects(a), Now{}, "", later).Words)
		b, _ := s.Run("B")
		require.True(t, b.Open)
		require.Equal(t, "Checking if it was created", ViewOf(b, Now{}, "", later).Words)
		later = later.Add(time.Hour)
	}
}

func withoutEffects(f File) File {
	f.Effects = nil
	return f
}

func TestARefusalStaysItsDay(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		outcome resourcev2.Outcome
		effect  resourcev2.Effect
		kept    time.Duration
	}{
		{resourcev2.Refused, resourcev2.EffectNone, day},
		{resourcev2.Succeeded, resourcev2.EffectAll, day},
		{resourcev2.Failed, resourcev2.EffectUnknown, day},
		{resourcev2.Unknown, resourcev2.EffectUnknown, 30 * day},
	} {
		t.Run(string(c.outcome), func(t *testing.T) {
			d := newDisk(t)
			s, err := open(d, start)
			require.NoError(t, err)
			require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
			require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
			_, err = s.Change("A", ended(c.outcome, c.effect, start))
			require.NoError(t, err)
			s, _ = d.restart(t, start)
			require.Empty(t, s.Expire(start.Add(c.kept)))
			require.ErrorIs(t, s.Begin(run("C", press1, LaneWrite)), ErrKnown)
			require.Equal(t, []string{"A"}, s.Expire(start.Add(c.kept+time.Second)))
			require.Equal(t, []string{"B"}, ids(s.Runs("")), "an open run has no end")
			_, err = s.Change("A", func(f *File) { f.Looks++ })
			require.ErrorIs(t, err, ErrNoRun)
			s, _ = d.restart(t, start)
			require.Equal(t, []string{"B"}, ids(s.Runs("")))
		})
	}
}

func TestAPageFindsItsRunsAfterARestart(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	second := run("A", press1, LaneWrite)
	second.Began++
	require.NoError(t, s.Begin(second))
	require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
	other := run("C", press1, LaneWrite)
	other.Plugin = "other"
	require.NoError(t, s.Begin(other))
	s, _ = d.restart(t, start)
	require.Equal(t, []string{"B", "A"}, ids(s.Runs("store")))
	require.Equal(t, []string{"C"}, ids(s.Runs("other")))
	require.Len(t, s.Runs(""), 3)
}

func TestAFailedSaveLeavesNoFile(t *testing.T) {
	file := pathOf(run("A", press1, LaneWrite))
	home := folderName + "/" + hash("store")
	for _, step := range []string{
		"write " + keyName, "mkdir " + home, "sync .", "sync runs", "create " + file, "write " + file, "rename " + file, "sync " + home,
	} {
		t.Run(step, func(t *testing.T) {
			d := newDisk(t)
			s, err := open(d, start)
			require.NoError(t, err)
			failed := false
			d.before = func(at string) error {
				if at == step && !failed {
					failed = true
					return syscall.ENOSPC
				}
				return nil
			}
			err = s.Begin(run("A", press1, LaneWrite))
			require.ErrorIs(t, err, syscall.ENOSPC)
			require.NotErrorIs(t, err, ErrLeft)
			require.NotContains(t, d.names(t), file)
			require.Empty(t, parts(d.names(t)))
			require.Empty(t, s.Runs(""))
			_, ok := s.Press("store", ByPerson, press1)
			require.False(t, ok, "the press is as new as before")
			require.NoError(t, s.Begin(run("A", press1, LaneWrite)), "the disk has room again")
		})
	}
}

func TestAFileThatCannotBeTakenBackIsSaid(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	home := folderName + "/" + hash("store")
	d.before = func(step string) error {
		if step == "sync "+home || strings.HasPrefix(step, "remove "+home) {
			return syscall.EIO
		}
		return nil
	}
	require.ErrorIs(t, s.Begin(run("A", press1, LaneWrite)), ErrLeft)
	d.before = nil
	require.NoError(t, s.Begin(run("B", press1, LaneWrite)))
	require.Equal(t, []string{"B"}, ids(s.Runs("")))
}

func TestAFullDiskHidesNoEnd(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(withoutEffects(run("A", press1, LaneMutate))))
	var told []string
	defer s.Subscribe(func(f File) { told = append(told, ViewOf(f, Now{}, "", start).Words) })()
	d.before = failAt("write", syscall.ENOSPC)
	f, err := s.Change("A", ended(resourcev2.Succeeded, resourcev2.EffectAll, start))
	require.ErrorIs(t, err, syscall.ENOSPC)
	require.Equal(t, "Created. Omniview could not save this", ViewOf(f, Now{}, "", start).Words)
	after, _ := (&disk{dir: d.dir}).ReadFile(pathOf(f))
	require.Equal(t, true, object(t, after)["open"], "the file is the one before, and whole")

	s.Expire(start)
	d.before = nil
	s.Expire(start)
	require.Equal(t, []string{"Created. Omniview could not save this", "Created. Omniview could not save this", "Created"}, told)
	s, _ = d.restart(t, start)
	a, _ := s.Run("A")
	require.Equal(t, "succeeded", a.Outcome)
}

// The process dies before each step of each thing that the store does. The next one finds the state before or after it.
func TestACrashAtEachStepLeavesTheOldOrTheNewState(t *testing.T) {
	begin := func(s *Store) error { return s.Begin(full("N", press2)) }
	for name, c := range map[string]struct {
		do    func(*Store) error
		check func(t *testing.T, s *Store, done bool)
	}{
		"begin": {begin, func(t *testing.T, s *Store, done bool) {
			_, there := s.Run("N")
			require.True(t, there || !done, "a run that was answered is on the disk")
			if !there {
				require.NoError(t, s.Begin(full("N", press2)))
			}
		}},
		"change": {func(s *Store) error {
			_, err := s.Change("A", ended(resourcev2.Succeeded, resourcev2.EffectAll, start))
			return err
		}, func(t *testing.T, s *Store, done bool) {
			a, ok := s.Run("A")
			require.True(t, ok)
			require.True(t, a.Outcome == "succeeded" || a.Open && !done)
			require.NotNil(t, a.Handle)
		}},
		"dismiss": {func(s *Store) error { return s.Dismiss("store") }, func(t *testing.T, s *Store, done bool) {
			require.False(t, done && s.Unreadable("store"))
			require.NoError(t, s.Dismiss("store"))
			require.False(t, s.Unreadable("store"))
		}},
		"expire": {func(s *Store) error { s.Expire(start.Add(48 * time.Hour)); return nil }, func(t *testing.T, s *Store, _ bool) {
			require.Subset(t, []string{"A", "E"}, ids(s.Runs("")))
			s.Expire(start.Add(48 * time.Hour))
			require.Equal(t, []string{"A"}, ids(s.Runs("")))
		}},
		"forget": {func(s *Store) error { return s.Forget("store") }, func(t *testing.T, s *Store, done bool) {
			require.NoError(t, s.Forget("store"))
			a, ok := s.Run("A")
			require.True(t, ok, "the facts stay")
			require.Nil(t, a.Handle)
			require.False(t, s.Unreadable("store"))
			require.True(t, done || len(s.Runs("")) == 2)
		}},
	} {
		t.Run(name, func(t *testing.T) { crashAtEachStep(t, name, c.do, c.check) })
	}
}

func crashAtEachStep(t *testing.T, name string, do func(*Store) error, check func(t *testing.T, s *Store, done bool)) {
	t.Helper()
	for n := 0; ; n++ {
		d := newDisk(t)
		d.put(t, pathOf(run("X", "broken", LaneWrite)), []byte("broken"))
		s, err := open(d, start)
		require.NoError(t, err)
		require.NoError(t, s.Begin(full("A", press1)))
		require.NoError(t, s.Begin(full("E", "press-ended")))
		_, err = s.Change("E", ended(resourcev2.Failed, resourcev2.EffectNone, start))
		require.NoError(t, err)
		if n%2 == 1 { // Each point also in a process that has not written before.
			s, d = d.restart(t, start)
		}
		left := n / 2
		d.before = func(string) error {
			if left == 0 {
				return errDead
			}
			left--
			return nil
		}
		err = do(s)
		reached := d.dead
		next, _ := d.restart(t, start)
		require.Empty(t, parts(d.names(t)))
		if name != "forget" {
			require.Len(t, next.others("store"), 1, "a file that cannot be read stays")
		}
		check(t, next, err == nil && !reached)
		if !reached && n%2 == 1 {
			require.Greater(t, n, 2, "it was stopped nowhere")
			return
		}
	}
}

// The key has a temporary file too, and it lies outside the folder.
func TestACrashLeavesNoPartOfTheKey(t *testing.T) {
	d := newDisk(t)
	d.put(t, keyName+".x.tmp", []byte("part"))
	d.put(t, "other.x.tmp", []byte("of somebody else"))
	d.restart(t, start)
	require.Equal(t, []string{"other.x.tmp"}, d.names(t))
}

func TestChangeKeepsWhatTheQuestionSaid(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	f := full("A", press1)
	require.NoError(t, s.Begin(f))
	f.Head.Target.Scope[0].Dimension = "changed by the caller"
	was, _ := s.Run("A")
	require.Equal(t, "area", was.Head.Target.Scope[0].Dimension)
	got, err := s.Change("A", func(f *File) {
		f.Format, f.RunID, f.Press, f.Asked, f.Plugin, f.By, f.Began, f.Lane = 9, "", "", "", "", "", 0, ""
		(*f.Head.Target.Scope[0].Values)[0], f.Head.Name = "x", "x"
		f.Effects[0].Label, f.System, f.Hint, f.Moved = "x", "x", "x", "x"
		f.Reference.Address.Authority = "today"
		f.Looks = 7
	})
	require.NoError(t, err)
	want := was.clone()
	want.Looks, want.Reference.Address.Authority = 7, "today"
	require.Equal(t, want, got)
	got.Objects[0].Label, got.Handle.Data[0] = "x", 'x'
	again, _ := s.Run("A")
	require.Equal(t, want, again, "nobody shares memory with the store")

	d.steps = nil
	_, err = s.Change("A", func(*File) {})
	require.NoError(t, err)
	require.Empty(t, d.steps, "no news is no save")
}

func TestTheNameThatTheServerGaveOutlivesItsReference(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	unnamed := run("A", press1, LaneWrite)
	unnamed.Head.Name = ""
	require.NoError(t, s.Begin(unnamed))
	require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
	for _, id := range []string{"A", "B"} {
		_, err = s.Change(id, func(f *File) { f.Reference = reference("slow-41"); f.TakeName(nil, nil) })
		require.NoError(t, err)
	}
	require.NoError(t, s.Forget("store"))
	s, _ = d.restart(t, start)
	a, _ := s.Run("A")
	require.Nil(t, a.Reference)
	require.Equal(t, "slow-41", a.Called())
	b, _ := s.Run("B")
	require.Empty(t, b.Named, "the person named it")
	require.Equal(t, "db-1", b.Called())
}

func TestForgetTakesTheHandlesAndKeepsTheFacts(t *testing.T) {
	d := newDisk(t)
	d.put(t, pathOf(run("X", press2, LaneWrite)), []byte("broken, with a handle: am9iLTQy"))
	s, _ := d.restart(t, start)
	require.NoError(t, s.Begin(full("A", press1)))
	other := full("B", press1)
	other.Plugin = "other"
	require.NoError(t, s.Begin(other))
	require.NoError(t, s.Forget("store"))
	a, err := s.Change("A", func(f *File) { f.Looks++; f.Handle = &Handle{Format: 1, Data: []byte("late")} })
	require.NoError(t, err)
	require.Nil(t, a.Handle, "a late answer brings none back")
	require.Equal(t, "db-1", a.Head.Name)
	require.Nil(t, a.Objects[0].Reference)
	require.Equal(t, "Final snapshot s-1", a.Objects[0].Label)
	b, _ := s.Run("B")
	require.NotNil(t, b.Handle)
	require.NotNil(t, b.Reference)

	// The plugin is there again, in another process, and a look finds the object. The moves that were answered are gone.
	s, _ = d.restart(t, start)
	a, err = s.Change("A", func(f *File) {
		ended(resourcev2.Succeeded, resourcev2.EffectAll, start)(f)
		f.Handle, f.Reference = &Handle{Format: 1, Data: []byte("late")}, reference("db-1")
	})
	require.NoError(t, err)
	require.Nil(t, a.Handle)
	require.Nil(t, a.Reference)
	require.Contains(t, ViewOf(a, Now{}, "", start).Words, "Created")
	a.Reference = reference("db-1")
	now := Now{Up: true, Place: "acct", Hint: "hint", System: "sys", Moved: "", Authority: "a1"}
	require.Equal(t, NotProven, Same(a, now), "by the place")
	a.Head.Place, now.Place = "", ""
	require.Equal(t, NotProven, Same(a, now), "by the hint")
	a.Hint, now.Hint = "", ""
	require.Equal(t, NotProven, Same(a, now), "by the system")
	a.System, now.System = "", ""
	require.Equal(t, NotProven, Same(a, now), "by the authority")
	for _, name := range d.names(t) {
		raw, readErr := d.ReadFile(name)
		require.NoError(t, readErr)
		if strings.Contains(name, hash("store")) {
			require.NotContains(t, string(raw), "handle")
		}
	}
}

func TestListenersHearEachRunInOrder(t *testing.T) {
	s, err := open(newDisk(t), start)
	require.NoError(t, err)
	var mu sync.Mutex
	var heard []int
	cancel := s.Subscribe(func(f File) {
		mu.Lock()
		heard = append(heard, f.Looks)
		mu.Unlock()
		if f.Looks == 0 { // A listener may change the run that it hears of.
			_, _ = s.Change(f.RunID, func(f *File) { f.Looks++ })
		}
		_ = s.Runs("")
	})
	var second []int
	defer s.Subscribe(func(f File) {
		mu.Lock()
		defer mu.Unlock()
		second = append(second, f.Looks)
	})()
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	var all sync.WaitGroup
	for range 20 {
		all.Go(func() { _, _ = s.Change("A", func(f *File) { f.Looks++ }) })
	}
	all.Wait()
	mu.Lock()
	require.Len(t, heard, 22)
	require.True(t, slices.IsSorted(heard))
	require.Equal(t, heard, second)
	mu.Unlock()
	cancel()
	_, err = s.Change("A", func(f *File) { f.Looks++ })
	require.NoError(t, err)
	require.Len(t, heard, 22)
}

// blocked holds the save of one file until the test lets it go.
func TestOneSlowSaveDelaysNoOtherRun(t *testing.T) {
	d := newDisk(t)
	s, err := open(d, start)
	require.NoError(t, err)
	require.NoError(t, s.Begin(run("A", press1, LaneWrite)))
	require.NoError(t, s.Begin(run("B", press2, LaneWrite)))
	slow := pathOf(run("A", press1, LaneWrite))
	reached, release := make(chan struct{}), make(chan struct{})
	s.files = blocked{files: d, name: slow, reached: reached, release: release}
	done := make(chan error, 1)
	go func() {
		_, changeErr := s.Change("A", func(f *File) { f.Looks++ })
		done <- changeErr
	}()
	<-reached
	_, err = s.Change("B", func(f *File) { f.Looks++ })
	require.NoError(t, err)
	a, _ := s.Run("A")
	require.Zero(t, a.Looks, "it is not shown before it is saved")
	close(release)
	require.NoError(t, <-done)
}

type blocked struct {
	files
	name             string
	reached, release chan struct{}
}

func (b blocked) ReplaceFile(name string, data []byte) error {
	if name == b.name {
		close(b.reached)
		<-b.release
	}
	return b.files.ReplaceFile(name, data)
}
