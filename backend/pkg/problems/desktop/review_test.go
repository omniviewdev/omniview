package desktop_test

import (
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

var checksSource = problems.Source{Name: "checks", Plugin: "demo", Connection: "c1"} //nolint:gochecknoglobals // A value of the tests.

func finding(sev severity.Severity, title, digest string) problems.Record {
	return problems.Record{
		Key: "f:1", Severity: sev, Title: title, Label: "Widget has failed", EvidenceDigest: digest, TargetName: "one",
		Subject: problems.Subject{
			Kind: problems.SubjectResource, Plugin: "demo", Connection: "c1", AddressKey: "one",
			Reference: &resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: "demo", Type: "widget", ID: "one", Scope: []resourcev2.ScopeEntry{{Dimension: "area", Value: "north"}},
			}},
		},
	}
}

// ask prepares a snooze of the one row that the query finds.
func (r *rig) ask(t *testing.T, query string, extra string) (actions.HubCall, desktop.Row) {
	t.Helper()
	answer, err := r.service.Search(t.Context(), `{"query":"`+query+`"}`)
	require.NoError(t, err)
	require.Len(t, answer.Rows, 1)
	call, err := desktop.SnoozeEntry(r.service).Run.Prepare(t.Context(), []byte(`{"id":"`+answer.Rows[0].ID+`"`+extra+`}`))
	require.NoError(t, err)
	return call, answer.Rows[0]
}

func TestTheQuestionOfASnoozeSaysWhatIsHiddenAndHowFar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksSource, []problems.Record{
			finding(severity.Error, "the widget has failed", "a"),
			{
				Key: "unread", Severity: severity.Info, Title: "Not checked.", Unknown: true,
				Subject: problems.Subject{Kind: problems.SubjectConnection, Plugin: "demo", Connection: "c1"},
			},
		}, nil)
		_, err := r.service.Publish(t.Context(), published)
		require.NoError(t, err)

		for query, one := range map[string]struct {
			subject, title string
			message        []string
		}{
			"severity:error widget": {"widget one (area north)", "error", []string{`"Widget has failed" (error)`, "on connection c1", "this one problem"}},
			"checked":               {"c1", "info", []string{"(info)", "on connection c1", "this one problem"}},
			"bundle":                {"demo", "error", []string{"(error)", "this one problem"}},
		} {
			call, row := r.ask(t, query, "")
			require.Equal(t, one.subject, call.Subject, query)
			require.Contains(t, call.Title, one.title, query)
			for _, part := range one.message {
				require.Contains(t, call.Message, part, query)
			}
			require.Contains(t, string(call.Arguments), row.Title, query)
		}
		until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
		call, _ := r.ask(t, "severity:error widget", `,"until":"`+until+`"`)
		ends, err := time.Parse(time.RFC3339, until)
		require.NoError(t, err)
		require.Contains(t, call.Message, "until "+asked(ends))
		require.NoError(t, call.Commit(t.Context()))
		answer, err := r.service.Search(t.Context(), `{"query":"is:snoozed"}`)
		require.NoError(t, err)
		require.Len(t, answer.Rows, 1)
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		answer, err = r.service.Search(t.Context(), `{"query":"is:snoozed"}`)
		require.NoError(t, err)
		require.Empty(t, answer.Rows, "the time asked for is the time kept")

		_, err = desktop.SnoozeEntry(r.service).Run.Prepare(t.Context(), []byte(`{"id":"x","clear":true,"until":"`+until+`"}`))
		require.ErrorContains(t, err, "not valid")
	})
}

func TestAYesHidesOnlyWhatWasAskedAbout(t *testing.T) {
	for name, change := range map[string]func(r *rig){
		"another severity": func(r *rig) {
			r.registry.Publish(checksSource, []problems.Record{finding(severity.Fatal, "the widget has failed", "a")}, nil)
		},
		"another sentence": func(r *rig) {
			r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "the widget burns", "a")}, nil)
		},
		"other evidence": func(r *rig) {
			r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "the widget has failed", "b")}, nil)
		},
		"a connection removed and made again": func(r *rig) {
			require.NoError(t, r.registry.Forget("demo", "c1"))
		},
		"a plugin uninstalled and installed": func(r *rig) {
			require.NoError(t, r.registry.ForgetPlugin("demo"))
		},
		"a connection that is not served": func(r *rig) {
			r.host.mu.Lock()
			defer r.host.mu.Unlock()
			r.host.serving = false
		},
	} {
		for kind, extra := range map[string]string{"snooze": "", "clear": `,"clear":true`} {
			t.Run(kind+" "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newRig(t)
					r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "the widget has failed", "a")}, nil)
					call, _ := r.ask(t, "", extra)

					change(r)

					require.ErrorIs(t, call.Commit(t.Context()), actions.ErrNothingWritten)
					for _, record := range r.registry.Snapshot().Records {
						require.NotEqual(t, problems.StateSnoozed, record.State)
					}
				})
			})
		}
	}
}

func TestATimedSnoozeOfAWindowsRowEndsWhenTheRowSaysAnotherThing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		publish := func(label string) {
			_, err := r.service.Publish(t.Context(), `{"source":"plugins","rows":[{"key":"k","severity":"error","label":"`+label+`"}]}`)
			require.NoError(t, err)
		}
		publish(`Harmless \"text\"`)
		until := time.Now().Add(100 * 365 * 24 * time.Hour).UTC().Format(time.RFC3339)
		call, _ := r.ask(t, "", `,"until":"`+until+`"`)
		require.Contains(t, call.Message, `A window reported "Harmless 'text'" (error)`)
		require.NoError(t, call.Commit(t.Context()))
		require.Equal(t, problems.StateSnoozed, r.registry.Snapshot().Records[0].State)

		_, err := r.service.Publish(t.Context(), `{"source":"plugins","rows":[{"key":"k","severity":"error","label":"x","title":"the real one"}]}`)
		require.NoError(t, err)

		require.Equal(t, problems.StateOpen, r.registry.Snapshot().Records[0].State)
	})
}

func TestASnoozeOfWhatAPluginWordedEndsWhenItSaysAnotherThing(t *testing.T) {
	for _, name := range []string{"alerts", "devtools"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				source := problems.Source{Name: name}
				said := problems.Record{
					Key: "k", Severity: severity.Error, Label: "Disk", Title: "full",
					Subject: problems.Subject{Kind: problems.SubjectPlugin, Plugin: "demo"},
				}
				r.registry.Publish(source, []problems.Record{said}, nil)
				until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
				call, _ := r.ask(t, "", `,"until":"`+until+`"`)
				require.Contains(t, call.Message, `A plugin reported "Disk"`)
				require.NoError(t, call.Commit(t.Context()))

				said.Title = "gone"
				r.registry.Publish(source, []problems.Record{said}, nil)

				require.Equal(t, problems.StateOpen, r.registry.Snapshot().Records[0].State)
			})
		})
	}
}

func TestTheQuestionSaysWhatEndsTheSnooze(t *testing.T) {
	until := "2000-01-01T01:00:00Z"
	said := asked(time.Date(2000, 1, 1, 1, 0, 0, 0, time.UTC))
	for name, one := range map[string]struct{ open, timed string }{
		"checks":      {"until what it says changes.", "until " + said + ", or until it gets worse."},
		"alerts":      {"until what it says changes.", "until " + said + ", or until its title or severity changes."},
		"devtools":    {"until what it says changes.", "until " + said + ", or until what it says changes."},
		"connections": {"until it fails in another way.", "until " + said + ", or until it fails in another way."},
		"actions":     {"until its run ends.", "until " + said + ", or until its run ends."},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				kind := problems.SubjectConnection
				if name == "alerts" || name == "devtools" {
					kind = problems.SubjectPlugin
				}
				r.registry.Publish(problems.Source{Name: name}, []problems.Record{{
					Key: "k", Severity: severity.Error, Class: "action.stuck", Label: "Connection failed", Title: "it",
					Subject: problems.Subject{Kind: kind, Plugin: "demo", Connection: "c1"},
				}}, nil)

				open, _ := r.ask(t, "", "")
				require.Contains(t, open.Message, "this one problem is hidden "+one.open)
				timed, _ := r.ask(t, "", `,"until":"`+until+`"`)
				require.Contains(t, timed.Message, "this one problem is hidden "+one.timed)
				if name == "connections" {
					require.NotContains(t, open.Message, "reported", "the word of a connection's failure is the host's")
				}
			})
		})
	}
}

func TestASnoozeGoesWithItsConnectionAndItsPlugin(t *testing.T) {
	for name, remove := range map[string]func(r *problems.Registry) error{
		"connection": func(r *problems.Registry) error { return r.Forget("demo", "c1") },
		"plugin":     func(r *problems.Registry) error { return r.ForgetPlugin("demo") },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "it", "a")}, nil)
				call, _ := r.ask(t, "", "")
				require.NoError(t, call.Commit(t.Context()))

				require.NoError(t, remove(r.registry))

				require.Equal(t, problems.StateOpen, r.registry.Snapshot().Records[0].State)
			})
		})
	}
}

func TestTheQuestionDrawsNoControlCharacter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		source := problems.Source{Name: "checks", Plugin: "demo", Connection: "c\u202e1"}
		r.registry.Publish(source, []problems.Record{{
			Key: "k", Severity: severity.Error, Title: "a\u202eb", Label: "c\u202ed",
			Subject: problems.Subject{Kind: problems.SubjectConnection, Plugin: "demo", Connection: "c\u202e1"},
		}}, nil)

		call, _ := r.ask(t, "", "")

		for _, text := range []string{call.Subject, call.Message, string(call.Arguments)} {
			require.NotContains(t, text, "\u202e")
		}
	})
}

func TestNothingIsAskedOfAProblemThatIsNotServed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "it", "a")}, nil)
		answer, err := r.service.Search(t.Context(), `{}`)
		require.NoError(t, err)
		r.host.mu.Lock()
		r.host.serving = false
		r.host.mu.Unlock()

		_, err = desktop.SnoozeEntry(r.service).Run.Prepare(t.Context(), []byte(`{"id":"`+answer.Rows[0].ID+`"}`))

		require.Error(t, err)
	})
}

func TestTwoWindowsThatSayOneThingAreOneProblem(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		first := r.windows.scope
		_, err := r.service.Publish(t.Context(), published)
		require.NoError(t, err)
		second := r.windows.open()
		_, err = r.service.Publish(t.Context(), published)
		require.NoError(t, err)
		require.Len(t, r.titles(t), 1)

		call, _ := r.ask(t, "bundle", "")
		require.NoError(t, call.Commit(t.Context()))
		answer, err := r.service.Search(t.Context(), `{"query":"is:snoozed"}`)
		require.NoError(t, err)
		require.Len(t, answer.Rows, 1, "one snooze is of the problem, whichever window says it")

		// One window saying it ended does not end it while the other says it.
		_, err = r.service.Publish(t.Context(), `{"source":"plugins","rows":[],"gone":["checks:f:1"]}`)
		require.NoError(t, err)
		require.Len(t, r.titles(t), 1)

		r.windows.close(first)
		require.Empty(t, r.titles(t), "what only the closed window said leaves")
		r.windows.close(second)

		// Said again by a window that opens, it is snoozed still.
		r.windows.open()
		_, err = r.service.Publish(t.Context(), published)
		require.NoError(t, err)
		answer, err = r.service.Search(t.Context(), `{"query":"is:snoozed"}`)
		require.NoError(t, err)
		require.Len(t, answer.Rows, 1)
	})
}

func TestTheLatestWindowsWordsAreTheProblems(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		say := func(title string) {
			_, err := r.service.Publish(t.Context(), `{"source":"plugins","rows":[{"key":"k","severity":"error","title":"`+title+`"}]}`)
			require.NoError(t, err)
		}
		// Many windows, so that no order of a map passes for the order of what was said.
		for _, title := range []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "last"} {
			r.windows.open()
			say(title)
		}

		require.Equal(t, []string{"last"}, r.titles(t))
	})
}

func TestAWindowThatIsAnotherOneAfterItPublishedLeavesNoRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		admissions := 0
		r.windows.admitted = func() {
			if admissions++; admissions == 1 {
				r.windows.open()
			}
		}

		_, err := r.service.Publish(t.Context(), published)

		require.Error(t, err)
		require.Empty(t, r.titles(t))
	})
}

// No synctest: a call that waits for its turn waits on a lock, which a bubble does not count as blocked.
func TestTwoPublicationsReachTheListInTheirOrder(t *testing.T) {
	r := newRig(t)
	held, release := make(chan struct{}), make(chan struct{})
	var admissions atomic.Int32
	r.windows.admitted = func() {
		// The second admission of the first call: what it said is in the list, and its turn is not over.
		if admissions.Add(1) == 2 {
			close(held)
			<-release
		}
	}
	say := func(title string) <-chan error {
		done := make(chan error, 1)
		go func() {
			_, err := r.service.Publish(t.Context(), `{"source":"plugins","rows":[{"key":"k","severity":"error","title":"`+title+`"}]}`)
			done <- err
		}()
		return done
	}
	first := say("first")
	<-held
	second := say("second")
	// A second that does not wait is over long before this; one that does is never over until the first is released.
	select {
	case err := <-second:
		t.Error("the second went before the first was done", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.Equal(t, "first", r.registry.Snapshot().Records[0].Title)
	close(release)
	require.NoError(t, <-first)
	require.NoError(t, <-second)
	require.Equal(t, "second", r.registry.Snapshot().Records[0].Title)
}

func TestAWindowThatEndedWhileItPublishedLeavesNoRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		admissions := 0
		r.windows.admitted = func() {
			// The window ends once it is let in, and before what it says is in the list; the next call finds it gone.
			if admissions++; admissions == 1 {
				r.windows.mu.Lock()
				defer r.windows.mu.Unlock()
				r.windows.refuse = actions.ErrNothingWritten
			}
		}

		_, err := r.service.Publish(t.Context(), published)

		require.Error(t, err)
		r.windows.mu.Lock()
		r.windows.refuse, r.windows.admitted = nil, nil
		r.windows.mu.Unlock()
		require.Empty(t, r.titles(t))
	})
}

func TestWhatAPagePublishesIsBoundedAndCleaned(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		long := strings.Repeat("x", 4<<10)
		for name, request := range map[string]string{
			"a large publication": `{"source":"plugins","rows":[],"gone":[]}` + strings.Repeat(" ", 2<<20),
			"too many gone":       `{"source":"plugins","rows":[],"gone":[` + strings.Repeat(`"a",`, 500) + `"a"]}`,
			"a long gone key":     `{"source":"plugins","rows":[],"gone":["` + long + `"]}`,
			"a long source name":  `{"source":"plugins","rows":[{"key":"k","severity":"error","sourceName":"` + long + `"}]}`,
			"a long target name":  `{"source":"plugins","rows":[{"key":"k","severity":"error","targetName":"` + long + `"}]}`,
			"a long category":     `{"source":"plugins","rows":[{"key":"k","severity":"error","category":"` + long + `"}]}`,
			"a long page":         `{"source":"plugins","rows":[{"key":"k","severity":"error","subject":{"kind":"page","page":"` + long + `"}}]}`,
		} {
			_, err := r.service.Publish(t.Context(), request)
			require.Error(t, err, name)
		}
		_, err := r.service.Publish(t.Context(), `{"source":"plugins","rows":[{"key":"k","severity":"error","category":"a\u202e","label":"b\u202e",
			"sourceName":"c\u202e","targetName":"d\u202e","subject":{"kind":"page","page":"e\u202e","plugin":"f\u202e","connection":"g\u202e"}}]}`)
		require.NoError(t, err)

		answer, err := r.service.Search(t.Context(), `{}`)
		require.NoError(t, err)
		row := answer.Rows[0]
		require.Equal(t, []string{"a", "b", "c", "d", "e", "f", "g"}, []string{
			row.Category, row.Label, row.SourceName, row.TargetName, row.Subject.Page, row.Subject.Plugin, row.Subject.Connection,
		})
	})
}

func TestNoEventFollowsAShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		// A change waits to be told when the service ends.
		r.registry.Publish(checksSource, []problems.Record{finding(severity.Error, "it", "a")}, nil)

		require.NoError(t, r.service.ServiceShutdown())
		r.registry.Publish(checksSource, nil, []string{"f:1"})
		time.Sleep(time.Second)
		synctest.Wait()

		require.Zero(t, r.sent())
	})
}

// A note is no problem, and is not asked about as one.
func TestTheQuestionOfANoteCallsItANote(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.registry.Publish(checksSource, []problems.Record{finding(severity.Info, "the widget may break", "a")}, nil)
		call, _ := r.ask(t, "is:note", "")
		require.Equal(t, "Snooze this note?", call.Title)
		require.Contains(t, call.Message, "this one note is hidden")
		timed, _ := r.ask(t, "is:note", `,"until":"`+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)+`"`)
		require.Contains(t, timed.Message, "this one note is hidden")
		cleared, _ := r.ask(t, "is:note", `,"clear":true`)
		require.Equal(t, "Show this note again?", cleared.Title)
		require.Contains(t, cleared.Message, "the snooze of this one note ends now")
	})
}
