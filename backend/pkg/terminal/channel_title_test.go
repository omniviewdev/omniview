//go:build !windows

package terminal

import (
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// THE TITLE ON THE STREAM (issue #695 step 4; docs/ui-next/terminal-channel-protocol.md section 4b).
//
// The host reads OSC 0 and 2 out of the output and says the title in a frame of its own (0x8c), to a page that asked for it in its attach,
// with the producer's fact "a program runs": the process group that holds the terminal's foreground is not the shell's, or the shell's
// integration said a command it vouched for has started and not ended. The page never infers it.

// shellTitleScript has the shell itself write one title twice, with a marker line after each, and wait for input: when the page has the last marker, everything before it is in its output.
const shellTitleScript = `printf '\033]2;shell title\007'; printf 'a\n'; printf '\033]2;shell title\007'; printf 'done\n'; read x`

// waitTitles waits until the page has taken n title frames and says them.
func waitTitles(t *testing.T, p *chanPage, n int) []titleWire {
	t.Helper()
	st := p.waitFor("title frames", func(s pageState) bool { return len(s.titles) >= n })
	require.Empty(t, st.faults, "the stream is as the protocol says")
	return st.titles
}

// waitOutput waits until the page has taken text in the output.
func waitOutput(t *testing.T, p *chanPage, text string) pageState {
	t.Helper()
	return p.waitFor(text+" in the output", func(s pageState) bool { return strings.Contains(string(s.bytes()), text) })
}

// titlesAfter is the title frames that the page has when it has taken text in the output and n of them. A title is a fact of the terminal and no position in its output: a sender that is awake while the pump puts a
// read in the ring sends the output before the title of it is settled, so the text alone does not say that the title came. A page that is sent fewer is given what it has, for the assertion to name.
func titlesAfter(t *testing.T, p *chanPage, text string, n int) []titleWire {
	t.Helper()
	waitOutput(t, p, text)
	for deadline := time.Now().Add(settle); len(p.state().titles) < n && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	return p.state().titles
}

func TestTheTitleAProgramSetsIsSaidWithTheFactThatAProgramRunsAndTheFactEndsWithTheProgram(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	// cat holds the foreground and writes back what it is typed (the terminal does not echo): a title typed to it is a title a program sets.
	info := m.startChannel(t, `stty -echo; printf 'up\n'; cat; printf 'after\n'; read x; printf 'barrier\n'; read x`, Options{})
	page := m.attachTitle(t, info.Cap, nil, false)
	ready := page.waitReady()
	guarded(t, "ready-says-title", func() {
		assert.Equal(t, 1, ready.Title, "the page asked for the frame of version 1: the ready frame says it is coming")
	})
	waitOutput(t, page, "up")
	require.Eventually(t, func() bool {
		busy, err := m.ChannelBusy(info.Cap)
		return err == nil && busy.State == StateBusy
	}, settle, 5*time.Millisecond, "the shell has handed the terminal to cat")

	page.input("\x1b]2;mytitle\x07\n")
	page.input("mark\n")
	waitOutput(t, page, "mark")
	got := waitTitles(t, page, 1)
	guarded(t, "title-while-the-program-runs", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "mytitle", Program: true}}, got, "the title, and the host's word that a program holds the terminal")
	})

	page.input("\x04") // the end of input: cat ends and the shell takes the terminal back
	waitOutput(t, page, "after")
	page.input("\n")
	got = titlesAfter(t, page, "barrier", 2)
	guarded(t, "title-detached-when-the-program-ends", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "mytitle", Program: true}, {V: 1, Title: "mytitle", Program: false}}, got,
			"the title is the program's no longer: the host says no program runs, and the page shows the shell's name; one frame for each change of the pair")
	})
	assert.Empty(t, page.state().faults)
}

func TestATitleTheShellSetsItselfIsNotAProgramsAndASameTitleIsOneFrame(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, shellTitleScript, Options{})
	page := m.attachTitle(t, info.Cap, nil, false)
	page.waitReady()
	got := titlesAfter(t, page, "done", 1)
	guarded(t, "same-title-is-one-frame", func() {
		assert.Len(t, got, 1, "the same title twice is said once")
	})
	require.NotEmpty(t, got, "the title was said")
	guarded(t, "shell-title-is-not-a-program", func() {
		assert.Equal(t, titleWire{V: 1, Title: "shell title", Program: false}, got[0], "the shell holds the foreground: no program runs, whatever the title says")
	})
}

func TestAPageThatDidNotAskIsSentNoTitleFrameAndReadyDoesNotSayOne(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, shellTitleScript, Options{})
	asked := m.attachTitle(t, info.Cap, nil, false)
	asked.waitReady()
	require.Len(t, titlesAfter(t, asked, "done", 1), 1, "a page that asks is sent the title")

	// The page that takes the terminal over does not ask: an unasked frame would break a page of this version 2 that never heard of it.
	plain := m.attach(t, info.Cap, nil)
	ready := plain.waitReady()
	waitOutput(t, plain, "done")
	guarded(t, "unasked-page-no-title", func() {
		assert.Empty(t, plain.state().titles, "a page that did not ask is sent no title frame")
		assert.Zero(t, ready.Title, "and ready does not say one is coming")
	})
	assert.Empty(t, plain.state().faults)
}

func TestAPageThatComesBackIsSentTheTitleTheHostHoldsAfterReady(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, shellTitleScript+`; printf 'barrier\n'; read x`, Options{})
	first := m.attachTitle(t, info.Cap, nil, false)
	first.waitReady()
	said := titlesAfter(t, first, "done", 1)
	guarded(t, "same-title-is-one-frame", func() { require.Len(t, said, 1) })
	first.detach()
	first.waitClosed()

	// It asks for the output from its end: there is nothing to replay, and the title is the host's fact, not part of the bytes.
	end := first.state().next
	second := m.attachTitle(t, info.Cap, &end, false)
	second.waitReady()
	second.input("\n")
	got := titlesAfter(t, second, "barrier", 1)
	guarded(t, "title-sent-to-a-page-that-comes-back", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "shell title", Program: false}}, got, "a reload gets the title the terminal has, though the bytes that set it are not replayed")
	})
	for _, seg := range second.state().segs {
		assert.GreaterOrEqual(t, seg.offset, end, "no output was replayed: what the page took is live")
	}
}

func TestATitleOfAHundredKilobytesAndOneWithControlsAreBoundedAndCleanOnTheStream(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	// The shell waits for a line between the titles: each one is stated alone, where output that came in one read would state only the last.
	script := `printf '\033]2;'; head -c 102400 /dev/zero | tr '\0' A; printf '\007'; printf 'first\n'; read x; ` +
		`printf '\033]2;a\302\205b\001\033[31mred\033[0m\177c\007'; printf 'second\n'; read x; ` +
		`printf '\033]0;\342\200\256evil\342\200\254\007'; printf 'third\n'; read x`
	info := m.startChannel(t, script, Options{})
	page := m.attachTitle(t, info.Cap, nil, false)
	page.waitReady()
	waitOutput(t, page, "first")
	waitTitles(t, page, 1)
	page.input("\n")
	waitOutput(t, page, "second")
	waitTitles(t, page, 2)
	page.input("\n")
	waitOutput(t, page, "third")
	got := waitTitles(t, page, 3)
	require.Len(t, got, 3, "the three titles, each said once")
	guarded(t, "title-is-bounded", func() {
		assert.Equal(t, strings.Repeat("A", maxTitleBytes), got[0].Title, "100 KB of text is cut to what a title keeps")
	})
	guarded(t, "title-has-no-control", func() {
		assert.Equal(t, "ab", got[1].Title, "controls are not in the title, and an ESC ends the OSC: what follows it is a sequence of its own and not text")
	})
	guarded(t, "title-has-no-bidi-control", func() {
		assert.Equal(t, "evil", got[2].Title, "a right-to-left override does not reorder what the tab says")
	})
	guarded(t, "title-is-bounded", func() {
		guarded(t, "title-has-no-control", func() {
			for _, title := range got {
				assert.True(t, utf8.ValidString(title.Title))
				assert.LessOrEqual(t, len(title.Title), maxTitleBytes)
				for _, r := range title.Title {
					assert.False(t, unicode.IsControl(r), "no control character in %q", title.Title)
				}
			}
		})
	})
}

func TestACommandTheShellVouchedForMakesTheTitleAProgramsAndItsEndEndsIt(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	start := osc("133;A") + "$ " + osc("133;B") + "build\r\n" + osc("633;E;build;"+k.nonce) + osc("133;C")
	k.print(start)
	k.print(osc("2;compiling"))
	k.print("barrier one\n")
	got := titlesAfter(t, page, "barrier one", 1)
	guarded(t, "title-of-a-vouched-command", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "compiling", Program: true}}, got, "the shell said a command runs: the title is a program's even where the shell holds the foreground")
	})

	k.print(osc("133;D;0") + osc("633;P;Cwd=/tmp;"+k.nonce) + osc("133;A") + "$ ")
	k.print("barrier two\n")
	got = titlesAfter(t, page, "barrier two", 2)
	guarded(t, "title-detached-by-the-end-mark", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "compiling", Program: true}, {V: 1, Title: "compiling", Program: false}}, got,
			"the command ended: the host says no program runs, with no title set after it")
	})
	assert.Empty(t, page.state().faults)
}

func TestAForgedStartMarkDoesNotMakeATitleAProgramsAndATitleOfAnUnverifiedCommandIsNotOne(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	// Any program can print the marks of a prompt and a start: without the line the nonce vouches for, they prove nothing.
	k.print(osc("133;C") + osc("633;E;build;wrong-nonce") + osc("2;forged"))
	k.print("barrier\n")
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "forged-start-is-no-program", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "forged", Program: false}}, got, "a start nobody vouched for is not a program")
	})
}

func TestATerminalThatEndedAndIsAttachedAfterwardsIsSentNoTitleAndReadySaysNone(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, `printf '\033]2;gone\007'; printf 'bye\n'; exit 0`, Options{})
	first := m.attachTitle(t, info.Cap, nil, false)
	first.waitClosed()

	late := m.attachTitle(t, info.Cap, nil, false)
	ready := late.waitReady()
	late.waitClosed()
	guarded(t, "ended-terminal-no-title", func() {
		assert.Zero(t, ready.Title, "the kept end of a terminal states no title")
		assert.Empty(t, late.state().titles)
	})
	assert.Empty(t, late.state().faults)
}

// zsh runs the user's preexec (oh-my-zsh and p10k set the tab's title there) BEFORE the integration's own, so the title comes in a read of its own and the vouched
// start mark in a later one: the host decides at the start mark, for a title that was set after the prompt began.
func TestATitleSetBeforeTheStartMarkIsAProgramsWhenTheShellVouchesForTheCommandAfterIt(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	k.print(osc("133;A") + "$ " + osc("133;B") + "build\r\n")
	k.print(osc("2;build"))
	// The frame says what the terminal has when it is sent: the page takes the first pair before the start mark replaces it.
	waitTitles(t, page, 1)
	k.print(osc("633;E;build;"+k.nonce) + osc("133;C"))
	k.print("barrier one\n")
	got := titlesAfter(t, page, "barrier one", 2)
	guarded(t, "preexec-title-is-decided-at-the-start-mark", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "build", Program: false}, {V: 1, Title: "build", Program: true}}, got,
			"the title came before the start mark, in another read: the start mark makes it a program's")
	})
	k.print(osc("133;D;0") + osc("133;A") + "$ ")
	k.print("barrier two\n")
	got = titlesAfter(t, page, "barrier two", 3)
	guarded(t, "preexec-title-is-decided-at-the-start-mark", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "build", Program: false}, {V: 1, Title: "build", Program: true}, {V: 1, Title: "build", Program: false}}, got, "and the end of the command ends it")
	})
}

// The same title and start mark in ONE read of the shell's output: the pair the terminal has after that read is the only one there was, a program's title.
func TestATitleAndItsStartMarkInOneReadAreOneFrameThatSaysAProgramRuns(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, false)
	page.waitReady()
	// The fake shell is quiet until it is typed to, so what the test hands the terminal is exactly one read.
	k.f.m.deliverChannel(k.f.m.chanOf(t, k.info), []byte(osc("133;A")+"$ "+osc("133;B")+"build\r\n"+osc("2;build")+osc("633;E;build;"+k.nonce)+osc("133;C")+"barrier\n"))
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "preexec-title-is-decided-at-the-start-mark", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "build", Program: true}}, got, "one read is one change of the pair: the title was never stated as the shell's")
	})
	assert.Empty(t, page.state().faults)
}

// Two reads, and a sender that is inside a Send while both come: it says the pair the terminal has when it gets to say it, not every pair there was.
func TestASenderThatIsBehindSaysTheTitleTheTerminalHasAndNotTheOneItReplaced(t *testing.T) {
	k := newMarked(t)
	s := k.f.m.chanOf(t, k.info)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, false)
	page.waitReady()
	sends, _ := page.f.counts()
	page.f.park(sends)
	k.f.m.deliverChannel(s, []byte(osc("133;A")+"$ "+osc("133;B")+"build\r\n"))
	require.Eventually(t, func() bool { begun, _ := page.f.counts(); return begun > sends }, settle, time.Millisecond, "the sender is inside a Send")
	k.f.m.deliverChannel(s, []byte(osc("2;build")))
	k.f.m.deliverChannel(s, []byte(osc("633;E;build;"+k.nonce)+osc("133;C")+"barrier\n"))
	page.f.release()
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "preexec-title-is-decided-at-the-start-mark", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "build", Program: true}}, got, "the pair that was replaced before it could be sent is not sent")
	})
	assert.Empty(t, page.state().faults)
}

func TestATitleFromBeforeThePromptIsNotMadeAProgramsByTheNextCommand(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	// The shell's own precmd title, then the prompt; the command that follows sets no title of its own: the old one is not its program's.
	k.print(osc("2;user@host: ~"))
	k.print(osc("133;A") + "$ " + osc("133;B") + "ls\r\n" + osc("633;E;ls;"+k.nonce) + osc("133;C"))
	k.print("barrier\n")
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "stale-title-is-not-made-a-programs", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "user@host: ~", Program: false}}, got, "a title set before the prompt is the shell's: a command that sets none does not borrow it")
	})
}

// A program that takes its title back (OSC 2 with no text) leaves no program under a title, and a read that follows says nothing more.
func TestAnEmptyTitleTakesTheTitleBackAndSaysNoProgramRunsUnderIt(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	info := m.startChannel(t, `stty -echo; printf 'up\n'; cat; printf 'after\n'; read x`, Options{})
	page := m.attachTitle(t, info.Cap, nil, false)
	page.waitReady()
	waitOutput(t, page, "up")
	require.Eventually(t, func() bool {
		busy, err := m.ChannelBusy(info.Cap)
		return err == nil && busy.State == StateBusy
	}, settle, 5*time.Millisecond, "the shell has handed the terminal to cat")
	page.input("\x1b]2;mytitle\x07\n")
	page.input("one\n")
	waitOutput(t, page, "one")
	waitTitles(t, page, 1)
	page.input("\x1b]2;\x07\n")
	page.input("two\n")
	got := titlesAfter(t, page, "two", 2)
	guardedAny(t, append([]string{"empty-title-is-no-program"}, programFaults()...), func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "mytitle", Program: true}, {V: 1, Title: "", Program: false}}, got, "the program took its title back while it still runs: no title, and no program under it")
	})
}

// bash puts the user's PS1 between the prompt-start and the input-start marks, and Debian's default PS1 sets the title there: that title is the shell's own, not the next command's.
func TestATitleThePromptDrawsBetweenItsMarksIsNotMadeAProgramsByTheNextCommand(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	k.print(osc("133;A") + osc("0;user@host: ~") + "$ " + osc("133;B"))
	k.print("ls\r\n" + osc("633;E;ls;"+k.nonce) + osc("133;C"))
	k.print("barrier\n")
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "prompt-title-is-not-made-a-programs", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "user@host: ~", Program: false}}, got, "the PS1's title, drawn between the marks of the prompt, is the shell's")
	})
}

// The same, with the command line and the start mark in reads of their own: the start mark comes alone, as it does when the shell draws the line before it runs it.
func TestATitleThePromptDrawsIsNotMadeAProgramsWhenTheStartMarkComesInAReadOfItsOwn(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	k.print(osc("133;A") + osc("0;user@host: ~") + "$ " + osc("133;B"))
	k.print("ls\r\n" + osc("633;E;ls;"+k.nonce))
	k.print(osc("133;C"))
	k.print("barrier\n")
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "prompt-title-is-not-made-a-programs", func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "user@host: ~", Program: false}}, got, "the PS1's title is the shell's, whichever read the start mark is in")
	})
}

// programFaults are the controls whose fault changes what the host says about a program: the tests of the title in the read of a start mark answer to each of them.
func programFaults() []string {
	return []string{
		"title-while-the-program-runs", "title-detached-when-the-program-ends", "same-title-is-one-frame", "title-of-a-vouched-command", "title-detached-by-the-end-mark",
		"shell-title-is-not-a-program", "forged-start-is-no-program", "title-sent-to-a-page-that-comes-back", "stale-title-is-not-made-a-programs", "preexec-title-is-decided-at-the-start-mark",
	}
}

// guardedAny is guarded for an assertion that several controls are named for: any of them switched off switches it off.
func guardedAny(t *testing.T, names []string, assertion func()) {
	t.Helper()
	if len(names) == 0 {
		assertion()
		return
	}
	guarded(t, names[0], func() { guardedAny(t, names[1:], assertion) })
}

// The prompt's title and a preexec title can both be pending in the read that carries the start mark: the one drawn at or before the end of the prompt is the shell's,
// the one set after it is the command's.
func TestAPromptTitleInTheReadOfTheStartMarkIsNotTheCommandsAndAPreexecTitleIs(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	k.print(osc("133;A") + osc("0;user@host: ~") + "$ " + osc("133;B") + "ls\r\n" + osc("633;E;ls;"+k.nonce) + osc("133;C"))
	k.print("barrier one\n")
	got := titlesAfter(t, page, "barrier one", 1)
	guardedAny(t, append([]string{"pending-prompt-title-is-not-made-a-programs"}, programFaults()...), func() {
		assert.Equal(t, []titleWire{{V: 1, Title: "user@host: ~", Program: false}}, got, "one read held the prompt with its title and the start mark: the title is the shell's")
	})
	k.print(osc("133;D;0") + osc("133;A") + "$ " + osc("133;B") + osc("2;build") + "build\r\n" + osc("633;E;build;"+k.nonce) + osc("133;C"))
	k.print("barrier two\n")
	got = titlesAfter(t, page, "barrier two", 2)
	guardedAny(t, append([]string{"pending-preexec-title-is-made-a-programs"}, programFaults()...), func() {
		require.NotEmpty(t, got)
		assert.Equal(t, titleWire{V: 1, Title: "build", Program: true}, got[len(got)-1], "a title set after the prompt, in the read of the start mark, is the command's")
	})
}

// ssh holds the foreground of a command the shell vouched for; the remote shell draws its own prompt, with the title its PS1 sets, before a foreign input-start mark. The prompt is
// not this terminal's: the title is the running command's (ssh's), whatever marks a program prints.
func TestARemotePromptTitleWhileAVouchedCommandRunsIsTheCommandsTitle(t *testing.T) {
	k := newMarked(t)
	page := k.f.m.attachTitle(t, k.info.Cap, nil, true)
	page.waitReady()
	k.print(osc("133;A") + "$ " + osc("133;B") + "ssh host\r\n" + osc("633;E;ssh host;"+k.nonce) + osc("133;C"))
	k.print(osc("133;A") + osc("0;remote: ~") + "remote$ " + osc("133;B"))
	k.print("barrier\n")
	got := titlesAfter(t, page, "barrier", 1)
	guarded(t, "remote-prompt-title-is-the-commands", func() {
		require.NotEmpty(t, got)
		assert.Equal(t, titleWire{V: 1, Title: "remote: ~", Program: true}, got[len(got)-1], "a command is running: the remote prompt's title is its title")
	})
}
