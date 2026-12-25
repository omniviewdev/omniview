package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/promql/recipe"
)

const (
	// maxQuestionLines is the most lines of a question, counted as lines of [questionColumns]: a longer one is more than a person reads through, so it is not put, and is a no.
	maxQuestionLines = 48
	// spareQuestionLines is the room that a preview of another plugin's subject keeps.
	spareQuestionLines = 3
	// questionColumns is the width that the lines of a question are counted at. The window breaks them where it must.
	questionColumns = 44
	// wideColumns is what a wide character counts for.
	wideColumns = 2
	// wideLetters are the ASCII characters that are about twice as wide as the others in a proportional font.
	wideLetters = "MWmw@%&"
	// isolate and isolateEnd are around each quoted text, so that letters written from right to left stay between its quotes (Unicode's first strong isolate). The
	// window draws what they hold as a text of its own direction.
	isolate, isolateEnd = "\u2068", "\u2069"
	// maxRemovalTextBytes is the most of each text of a removal's question, which must be shown however long the texts are.
	maxRemovalTextBytes = 40
	// removalTailLines is the room that the names of a removal's readers leave for what follows them: how many more there are, and the closing sentence.
	removalTailLines = 5
	// maxWithdrawals is how many questions of a plugin may be taken back within a cool-down before its questions are held: each one opened a window.
	maxWithdrawals = 3
	// maxNos is how many noes to a plugin's questions within a cool-down hold all of them.
	maxNos = 3
	// maxTitleHost is the most of a host that a title says, and titleHostStart how much of it is the start: the rest is the end, which says whose host it is.
	maxTitleHost, titleHostStart = 64, 16
	// askingTopic is the event that says to the windows that a question of datasource settings is up ("true") or gone ("false"), so that the window that waits says so.
	askingTopic = "signals/asking"
)

// configApproverFor is who answers the questions of datasource settings: whoever answers those of credential grants. A development instance says yes to both, and every
// other puts them in the host's consent window, where every other question of the host is asked. An instance with neither does nothing that asks. asking hears that a
// question is up, and that it is gone.
func configApproverFor(grants plugin.GrantApprover, window *actions.Broker, asking func(open bool)) hubsignals.ConfigApprover {
	switch approver := grants.(type) {
	case autoApprover:
		return approver
	case *dialogApprover:
		return &signalsApprover{
			window: window, asking: asking, now: time.Now, mu: sync.Mutex{}, standing: false,
			refused: map[[sha256.Size]byte]time.Time{}, lastNo: map[[sha256.Size]byte]time.Time{}, noes: map[string][]time.Time{}, held: map[string]time.Time{},
			withdrawn: map[string][]time.Time{},
		}
	}
	return nil
}

// ApproveConfig says yes for a development instance.
func (autoApprover) ApproveConfig(context.Context, hubsignals.ConfigQuestion) error { return nil }

// signalsApprover puts a question about datasource settings in the host's consent window, which takes it down when the caller gives up. A page can make the host ask,
// so one of these questions stands at a time and a second one is a no and is not kept. The host cannot tell a question that a person pressed for from one that a page
// asked on its own, so one no holds nothing: a person may try again. A second no to the same question within a cool-down holds it for a cool-down, and a third no to
// a plugin's questions holds all of them, since a page can change a question's text at will. A question that was shown and that nobody answered in time holds at
// once. One that the caller withdrew is no answer, but after a few of a plugin within a cool-down its questions are held too. One that was never shown counts for
// nothing. Every failure is a no.
type signalsApprover struct {
	window *actions.Broker
	asking func(open bool)
	now    func() time.Time

	mu       sync.Mutex
	standing bool
	// refused is when each question that is held may be put again, and lastNo when each question was last refused.
	refused, lastNo map[[sha256.Size]byte]time.Time
	// noes is when a plugin's questions were lately refused, and held when its questions may be put again.
	noes map[string][]time.Time
	held map[string]time.Time
	// withdrawn is when the questions of a plugin that were shown were lately taken back.
	withdrawn map[string][]time.Time
}

// ApproveConfig answers nil only when a person pressed the button that allows the question as it was shown, in time.
func (a *signalsApprover) ApproveConfig(ctx context.Context, question hubsignals.ConfigQuestion) error {
	title, message, fits := configQuestionText(question)
	if !fits {
		return hubsignals.ErrQuestionTooLong
	}
	confirmation, err := configConfirmation(&question, title, message)
	if err != nil || ctx.Err() != nil || !a.take() {
		return hubsignals.ErrNotConfirmed
	}
	defer a.give()
	asked := sha256.Sum256([]byte(title + "\n" + message))
	if a.coolingDown(question.Plugin, asked) {
		return hubsignals.ErrAskedTooSoon
	}
	a.asking(true)
	defer a.asking(false)
	var shown atomic.Bool
	approved, reason := a.window.Ask(actions.OnShown(ctx, func() { shown.Store(true) }), confirmation)
	switch {
	case approved && ctx.Err() == nil:
		return nil
	case !shown.Load():
	case reason == "denied" || reason == "timeout":
		a.countNo(question.Plugin, asked, reason == "denied")
	case reason == "cancelled":
		a.countWithdrawal(question.Plugin)
	}
	return hubsignals.ErrNotConfirmed
}

func (a *signalsApprover) take() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	taken := !a.standing
	a.standing = true
	return taken
}

func (a *signalsApprover) give() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.standing = false
}

// configConfirmation is the question as the consent window shows it: the host's title and lines, and in the details the ids and the settings by their own names.
func configConfirmation(q *hubsignals.ConfigQuestion, title, message string) (access.Confirmation, error) {
	var out access.Confirmation
	settings := make(map[string]string, len(q.Settings))
	for _, setting := range q.Settings {
		settings[setting.Name] = setting.Value
	}
	product := ""
	if q.Type != nil {
		product = q.Type.ID
	}
	details, err := json.Marshal(struct {
		Plugin     string            `json:"plugin"`
		Connection string            `json:"connection"`
		Datasource string            `json:"datasource,omitempty"`
		Type       string            `json:"type,omitempty"`
		Settings   map[string]string `json:"settings,omitempty"`
	}{q.Plugin, q.Connection, q.DatasourceID, product, settings})
	if err != nil {
		return out, err
	}
	out.Kind, out.SessionID, out.Stage = string(invocation.KindWindow), q.Session, "settings"
	out.Title, out.Message, out.Label, out.Effect = title, message, "Allow", string(sdkaction.EffectWrite)
	if q.Operation == hubsignals.ConfigDelete {
		out.Label, out.Effect = "Delete", string(sdkaction.EffectDestructive)
	}
	out.PluginID, out.ConnectionID = q.Plugin, q.Connection
	out.Target.Provider, out.Target.Connection, out.Target.Action = q.Plugin, q.Connection, "signals.datasource"
	out.ArgumentsJSON = string(details)
	return out, nil
}

func (a *signalsApprover) coolingDown(plugin string, asked [sha256.Size]byte) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for question, until := range a.refused {
		if !now.Before(until) {
			delete(a.refused, question)
		}
	}
	for held, until := range a.held {
		if !now.Before(until) {
			delete(a.held, held)
		}
	}
	for refused, at := range a.lastNo {
		if !now.Before(at.Add(grantCooldown)) {
			delete(a.lastNo, refused)
		}
	}
	for _, lately := range []map[string][]time.Time{a.noes, a.withdrawn} {
		for plugin, at := range lately {
			if !now.Before(at[len(at)-1].Add(grantCooldown)) {
				delete(lately, plugin)
			}
		}
	}
	_, same := a.refused[asked]
	_, held := a.held[plugin]
	return same || held
}

// countNo holds what a refused question has earned (signalsApprover): pressed is whether the person pressed the no.
func (a *signalsApprover) countNo(plugin string, asked [sha256.Size]byte, pressed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	until := now.Add(grantCooldown)
	if at, again := a.lastNo[asked]; !pressed || again && now.Before(at.Add(grantCooldown)) {
		a.refused[asked] = until
	}
	a.lastNo[asked] = now
	if lately(a.noes, plugin, now) >= maxNos {
		a.held[plugin] = until
	}
}

// countWithdrawal holds the plugin's questions when too many of them were taken back within a cool-down.
func (a *signalsApprover) countWithdrawal(plugin string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if lately(a.withdrawn, plugin, now) >= maxWithdrawals {
		a.held[plugin] = now.Add(grantCooldown)
	}
}

// lately adds now to the plugin's times within a cool-down, drops those before it, and answers how many there are.
func lately(times map[string][]time.Time, plugin string, now time.Time) int {
	kept := slices.DeleteFunc(times[plugin], func(then time.Time) bool { return !now.Before(then.Add(grantCooldown)) })
	times[plugin] = append(kept, now)
	return len(times[plugin])
}

// configQuestionText is the title and the message of a question, in the host's words: the facts, a line each, and after an empty line what explains them, which the
// window keeps behind a help glyph. Where it goes and with which credential come first; every text that a page or a plugin chose is quoted and cleaned ([visible]), no
// setting is cut, and a text that the hub cut says its whole length. It answers false, and no message, for a question that is too long to read.
func configQuestionText(q hubsignals.ConfigQuestion) (string, string, bool) {
	title := questionTitle(&q)
	message, fits := questionMessage(&q)
	// A preview of another plugin's subject says more than any other question: its expression, which a recipe wrote, is
	// cut until the rest has room, and the question is refused only when nothing is left to cut.
	if q.Receiver != nil && (!fits || !withRoom(message)) {
		message, fits = cutToFit(q, message, fits)
	}
	return title, message, fits
}

// minExpressionBytes is the least of an expression that a question keeps.
const minExpressionBytes = 40

// questionSize is how many lines of [questionColumns] a message takes.
func questionSize(message string) int {
	size := 0
	for line := range strings.SplitSeq(message, "\n") {
		size += max(1, (columns(line)+questionColumns-1)/questionColumns)
	}
	return size
}

// withRoom says whether a message leaves the lines that a preview keeps spare.
func withRoom(message string) bool {
	return questionSize(message) <= maxQuestionLines-spareQuestionLines
}

// cutToFit is the question with the longest cut of its expression that leaves the spare lines, and where none does, the
// longest that the question fits with. A question that no cut fits is returned as it was given.
func cutToFit(q hubsignals.ConfigQuestion, message string, fits bool) (string, bool) {
	at := slices.IndexFunc(q.Details, func(d hubsignals.QuestionDetail) bool { return d.Kind == hubsignals.DetailExpression })
	if at < 0 || len(q.Details[at].Value.Text) <= minExpressionBytes {
		return message, fits
	}
	shown := q
	render := func(limit int) (string, bool) {
		shown.Details = cutExpression(q.Details, limit)
		return questionMessage(&shown)
	}
	whole := len(q.Details[at].Value.Text)
	for _, enough := range [...]func(string, bool) bool{
		func(m string, ok bool) bool { return ok && withRoom(m) },
		func(_ string, ok bool) bool { return ok },
	} {
		if !enough(render(minExpressionBytes)) {
			continue
		}
		// A longer cut never takes fewer lines, so the longest that is enough is found by halving.
		low, high := minExpressionBytes, whole
		for low < high {
			if longer := high - (high-low)>>1; enough(render(longer)) {
				low = longer
			} else {
				high = longer - 1
			}
		}
		return render(low)
	}
	return message, fits
}

func questionMessage(q *hubsignals.ConfigQuestion) (string, bool) {
	out := &questionLines{lines: nil, why: nil}
	switch {
	case q.Binding != nil:
		writeBinding(out, q)
	case q.Operation == hubsignals.ConfigDelete:
		writeRemoval(out, q)
	default:
		writeQuestion(out, q)
	}
	out.explain("Allow it only if you asked for it yourself.")
	return out.message()
}

// cutExpression is the details with the expression held to limit bytes. Its length in all stays, which the line says.
func cutExpression(details []hubsignals.QuestionDetail, limit int) []hubsignals.QuestionDetail {
	out := slices.Clone(details)
	for i := range out {
		text := &out[i].Value.Text
		if out[i].Kind != hubsignals.DetailExpression || len(*text) <= limit {
			continue
		}
		end := limit
		for end > 0 && !utf8.RuneStart((*text)[end]) {
			end--
		}
		*text = (*text)[:end]
	}
	return out
}

// middle is the start and the end of a text that is longer than head and tail, with what is between them left out. The
// text may be a plugin's, and not UTF-8.
func middle(text string, head, tail int) string {
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	from := len(text) - tail
	for from < len(text) && !utf8.RuneStart(text[from]) {
		from++
	}
	return text[:head] + ".." + text[from:]
}

func questionTitle(q *hubsignals.ConfigQuestion) string {
	switch q.Operation {
	case hubsignals.ConfigSave:
		if q.Replaces != nil {
			return "Replace a datasource?"
		}
		return "Save a new datasource?"
	case hubsignals.ConfigDelete:
		return "Delete a datasource?"
	case hubsignals.ConfigTest:
		return "Test a datasource?"
	case hubsignals.ConfigDiscover:
		return "Read label values?"
	case hubsignals.ConfigPreview:
		return "Run a query preview?"
	case hubsignals.ConfigBind:
		return "Share resource names with a plugin?"
	case hubsignals.ConfigSendSignIn:
		return "Send " + shortened(q.SignIn.Name) + " to " + sentTo(q) + "?"
	case hubsignals.ConfigSetUp:
		return "Add a datasource?"
	}
	return "Change datasource settings?"
}

// sentTo is the host and port that the sign-in goes to, which the message says with their scheme. A long one is cut in its middle, never at its end.
func sentTo(q *hubsignals.ConfigQuestion) string {
	_, host, _ := strings.Cut(q.SendsTo, "://")
	if runes := []rune(host); len(runes) > maxTitleHost {
		host = string(runes[:titleHostStart]) + "…" + string(runes[len(runes)-(maxTitleHost-titleHostStart-1):])
	}
	return visible(host)
}

// writeSignIn says which sign-in a source that is tried or set up uses, ahead of where it goes.
func writeSignIn(out *questionLines, q *hubsignals.ConfigQuestion) {
	switch signIn := q.SignIn; {
	case signIn == nil:
	case q.Operation == hubsignals.ConfigSendSignIn:
		out.addf("Send the saved sign-in %s", quoted(signIn.Name))
		writeSavedAs(out, signIn)
	case q.Operation == hubsignals.ConfigSetUp && signIn.Typed:
		out.addf("It saves the typed sign-in as %s and uses it.", quoted(signIn.Name))
	case q.Operation == hubsignals.ConfigSetUp:
		// The question is the grant of the credential to the plugin, as the one about a binding of a slot is.
		out.addf("Saved sign-in: %s", quoted(signIn.Name))
		writeSavedAs(out, signIn)
		out.addf("The plugin is then let read it.")
	default:
		out.addf("It sends the sign-in that was typed.")
	}
}

// writeSavedAs tells a saved sign-in from another of its name, which a page can give it with no question.
func writeSavedAs(out *questionLines, signIn *hubsignals.QuestionSignIn) {
	out.addf("%s, saved %s", quoted(signIn.Type), signIn.Created.UTC().Format(time.DateOnly))
}

// writeShares says which connections a new source is told of, and what that lets leave them: one line for a connection, under its plugin, so that
// many fit a question.
func writeShares(out *questionLines, shares []hubsignals.BindingQuestion) {
	if len(shares) == 0 {
		return
	}
	out.addf("The names, kinds and scopes of the resources of these connections are then told to the plugin, which runs queries on them that their plugins wrote, until you remove the sharing:")
	sorted := slices.Clone(shares)
	slices.SortStableFunc(sorted, func(a, b hubsignals.BindingQuestion) int { return strings.Compare(a.About.Plugin, b.About.Plugin) })
	for i, share := range sorted {
		if i == 0 || sorted[i-1].About.Plugin != share.About.Plugin {
			out.addf("%s, id %s:", quoted(share.About.PluginName), quoted(share.About.Plugin))
		}
		out.addf("%s", sharedLine(&share))
		for _, value := range share.Values {
			writeWarning(out, hubsignals.QuestionSetting{Name: value.Name, Value: value.Value, URL: false, URLOrigins: nil, Changed: false})
		}
	}
}

// sharedLine is the one line of a connection that a new source is shared with: its name, its id where that is another, the values of the recipes'
// inputs, and what the sharing keeps and ends.
func sharedLine(share *hubsignals.BindingQuestion) string {
	var line strings.Builder
	line.WriteString("  " + quoted(share.About.ConnectionName))
	if share.About.Connection != share.About.ConnectionName {
		line.WriteString(", id " + quoted(share.About.Connection))
	}
	for _, value := range share.Values {
		line.WriteString(", " + quoted(value.Name) + ": " + quoted(value.Value))
	}
	for _, kept := range share.Kept {
		line.WriteString(", stays shared: " + quoted(kept.Datasource))
	}
	if share.Wide != nil {
		line.WriteString("; ends the sharing of every datasource")
	}
	return line.String()
}

// writeBinding says who is told of whose resources: what leaves, before any name, and then each side by its names and ids.
func writeBinding(out *questionLines, q *hubsignals.ConfigQuestion) {
	out.addf("If you allow it, the names, kinds and scopes of its resources leave one connection and are told to another plugin, until you remove this sharing.")
	out.addf("That plugin also runs queries that the plugin of those resources wrote, with the credentials of its own connection.")
	out.addf("That plugin may pass the names on to its own server, and its answers appear as this connection's signals.")
	side := func(label string, c hubsignals.NamedConnection) {
		out.addf("%s: plugin %s", label, quoted(c.PluginName))
		out.addf("  its id %s", quoted(c.Plugin))
		out.addf("  connection %s", quoted(c.ConnectionName))
		out.addf("  its id %s", quoted(c.Connection))
	}
	side("Receives the names", q.Binding.Told)
	writeShared(out, q)
	side("Whose names", q.Binding.About)
	writeValues(out, q.Binding)
}

// writeShared says which datasources are asked once the binding is made: what it ends, and what stays beside it.
func writeShared(out *questionLines, q *hubsignals.ConfigQuestion) {
	kept := q.Binding.Kept
	if q.DatasourceID == "" {
		out.addf("  Datasource: every datasource of that connection")
		if len(kept) != 0 {
			out.addf("  These keep the values that they were shared with:")
		}
	} else {
		out.addf("  Datasource: %s", quoted(q.Datasource))
		out.addf("  its id %s", quoted(q.DatasourceID))
		if q.Binding.Wide != nil {
			out.addf("  This ends the sharing of every datasource of that connection.")
		}
		if len(kept) == 0 {
			out.addf("  Only this datasource is asked about this connection's resources.")
		} else {
			out.addf("  Only the shared datasources are asked about this connection's resources: this one, and those shared before:")
		}
	}
	for _, binding := range kept {
		if name := q.Binding.Names[binding.Datasource]; name != "" {
			out.addf("    datasource %s, its id %s", quoted(name), quoted(binding.Datasource))
			continue
		}
		out.addf("    datasource %s", quoted(binding.Datasource))
	}
}

// writeValues shows the values of the binding, and against those that held for its datasource before, which are of the
// binding that it replaces or ends, what is new, changed and removed.
func writeValues(out *questionLines, q *hubsignals.BindingQuestion) {
	before := q.Replaces
	if before == nil {
		before = q.Wide
	}
	var old []hubsignals.BindingValue
	if before != nil {
		old = before.Values
	}
	if len(q.Values) == 0 && len(old) == 0 {
		return
	}
	named := func(name string) func(hubsignals.BindingValue) bool {
		return func(v hubsignals.BindingValue) bool { return v.Name == name }
	}
	show := func(format, name, value string) {
		out.addf(format, quoted(name), quoted(value))
		writeWarning(out, hubsignals.QuestionSetting{Name: name, Value: value, URL: false, URLOrigins: nil, Changed: false})
	}
	out.addf("Values that its queries are sent with:")
	for _, value := range q.Values {
		switch at := slices.IndexFunc(old, named(value.Name)); {
		case before != nil && at < 0:
			show("  %s (new): %s", value.Name, value.Value)
		case before != nil && old[at].Value != value.Value:
			show("  %s (changed): %s", value.Name, value.Value)
			out.addf("    was %s", quoted(old[at].Value))
		default:
			show("  %s: %s", value.Name, value.Value)
		}
	}
	for _, value := range old {
		if !slices.ContainsFunc(q.Values, named(value.Name)) {
			show("  Removed: %s: %s", value.Name, value.Value)
		}
	}
}

// writeRemoval says which datasource is removed, and nothing that could keep it from being asked: a removal sends nothing.
func writeRemoval(out *questionLines, q *hubsignals.ConfigQuestion) {
	out.addf("Datasource: %s", shortened(q.Datasource))
	out.addf("Id: %s", shortened(q.DatasourceID))
	out.addf("Plugin: %s", shortened(q.Plugin))
	out.addf("Connection: %s", shortened(q.Connection))
	if len(q.Stops) != 0 {
		writeStops(out, q.Stops)
	}
}

// writeStops names the connections that a removal ends the reading of, as many as the dialog shows whole: a removal is asked about however many there are, and says
// how many more.
func writeStops(out *questionLines, stops []hubsignals.NamedConnection) {
	out.addf("These connections stop reading from it:")
	for i, reader := range stops {
		out.addf("  %s", shortened(reader.ConnectionName))
		if message, fits := out.message(); !fits || questionSize(message) > maxQuestionLines-removalTailLines {
			out.lines = out.lines[:len(out.lines)-1]
			out.addf("  and %d more", len(stops)-i)
			return
		}
	}
}

// shortened is a quoted text of at most [maxRemovalTextBytes], which says the length of a text that it cut.
func shortened(text string) string {
	if len(text) <= maxRemovalTextBytes {
		return quoted(text)
	}
	end := maxRemovalTextBytes
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return fmt.Sprintf("%s (cut: %d bytes in all)", quoted(text[:end]), len(text))
}

func writeQuestion(out *questionLines, q *hubsignals.ConfigQuestion) {
	// The connection's own source has no datasource and no settings that are not saved.
	drafted := q.Operation == hubsignals.ConfigTest || q.Operation == hubsignals.ConfigSendSignIn || q.Operation == hubsignals.ConfigSetUp
	own := q.DatasourceID == "" && !drafted
	writeSignIn(out, q)
	switch {
	case !own:
		writeDestinations(out, q)
		writeCredential(out, q)
	case q.Receiver != nil:
		out.addf("The access of the provider's connection is used.")
	default:
		out.addf("The connection's own access is used.")
	}
	switch {
	case q.Receiver != nil && q.Subject != nil:
		writeCrossing(out, q.Receiver, q.Subject)
	case q.PluginName != "":
		out.addf("Plugin: %s (%s)", quoted(q.PluginName), visible(q.Plugin))
		out.addf("Connection: %s", quoted(q.Connection))
	default:
		out.addf("Plugin: %s", quoted(q.Plugin))
		out.addf("Connection: %s", quoted(q.Connection))
	}
	writeDatasource(out, q, own)
	writeType(out, q)
	writeSettings(out, q)
	subjected := false
	details := q.Details
	if q.Receiver != nil {
		details = writeFromResource(out, writeRecipe(out, details))
	}
	for _, detail := range details {
		// The lines of the subject stand under one heading, so that each has its width for what it names.
		if detail.Kind == hubsignals.DetailSubject && !subjected {
			out.addf("Subject:")
			subjected = true
		}
		if q.Receiver != nil && writeOpaque(out, detail) {
			continue
		}
		writeDetail(out, detail)
	}
	writeShares(out, q.Shares)
	if q.Operation == hubsignals.ConfigSendSignIn {
		out.addf("A yes holds for %d minutes, for this window and these settings alone.", hubsignals.SignInYes/time.Minute)
	}
}

// writeRecipe writes the recipe and its evaluator on one line, where the details begin with them, and returns the rest.
func writeRecipe(out *questionLines, details []hubsignals.QuestionDetail) []hubsignals.QuestionDetail {
	if len(details) < 2 || details[0].Kind != hubsignals.DetailRecipe || details[1].Kind != hubsignals.DetailEvaluator {
		return details
	}
	out.addf("Recipe: %s, evaluator %s", quoted(details[0].Value.Text), quoted(details[1].Value.Text))
	return details[2:]
}

// writeFromResource writes on one line the params whose values are filled from the resource, each with its value, and
// returns the details that are left, in their order. The line stands where the first of them stood.
func writeFromResource(out *questionLines, details []hubsignals.QuestionDetail) []hubsignals.QuestionDetail {
	from := func(d hubsignals.QuestionDetail) bool {
		return d.Kind == hubsignals.DetailParam && recipe.ReservedInput(d.Value.Text) && d.Value.Bytes == len(d.Value.Text)
	}
	first := slices.IndexFunc(details, from)
	if first < 0 {
		return details
	}
	for _, detail := range details[:first] {
		writeDetail(out, detail)
	}
	var filled []string
	var rest []hubsignals.QuestionDetail
	for _, detail := range details[first:] {
		if from(detail) {
			filled = append(filled, quoted(detail.Name)+" = "+quoted(detail.Value.Text))
			continue
		}
		rest = append(rest, detail)
	}
	out.addf("From the resource: %s", strings.Join(filled, ", "))
	return rest
}

// writeCrossing says who gets what when the resource is of another plugin than the one that is asked.
func writeCrossing(out *questionLines, receiver, subject *hubsignals.NamedConnection) {
	out.addf("This resource's name and query go to the plugin below, to run on its access.")
	out.addf("Plugin: %s, id %s", quoted(receiver.PluginName), quoted(receiver.Plugin))
	writeConnection(out, "The provider's connection: ", receiver)
	out.addf("Resource of: %s, id %s", quoted(subject.PluginName), quoted(subject.Plugin))
	writeConnection(out, "  connection ", subject)
}

const (
	// maxConnectionNameBytes is the most of a connection's name that a preview of another plugin's subject shows whole,
	// and the head and tail what it shows of a longer one.
	maxConnectionNameBytes             = 40
	connectionNameHead, connectionTail = 12, 20
	// An incarnation that is an id, of more than shortOpaqueBytes and up to idBytes, is shown by its first and last
	// idEnd bytes. A longer one is shown whole.
	shortOpaqueBytes, idBytes, idEnd = 24, 40, 8
)

// writeConnection names a connection once when its name is its id, and otherwise its name, cut in its middle when it is
// long, and then its id, which is never cut.
func writeConnection(out *questionLines, label string, c *hubsignals.NamedConnection) {
	if c.ConnectionName == c.Connection {
		out.addf("%s%s", label, quoted(c.Connection))
		return
	}
	if name := c.ConnectionName; len(name) > maxConnectionNameBytes {
		out.addf("%s%s (cut, %d bytes)", label, quoted(middle(name, connectionNameHead, connectionTail)), len(name))
	} else {
		out.addf("%s%s", label, quoted(name))
	}
	out.addf("  its id %s", quoted(c.Connection))
}

// writeOpaque writes the start and the end of the part of a subject that no person reads through, an incarnation that
// is an id, with its length, and says whether it did.
func writeOpaque(out *questionLines, detail hubsignals.QuestionDetail) bool {
	if detail.Kind != hubsignals.DetailSubject || detail.Name != "incarnation" {
		return false
	}
	text := detail.Value.Text
	if detail.Value.Bytes != len(text) || len(text) <= shortOpaqueBytes || len(text) > idBytes {
		return false
	}
	out.addf("  %s: %s (cut, %d bytes)", quoted(detail.Name), quoted(middle(text, idEnd, idEnd)), len(text))
	return true
}

func writeDatasource(out *questionLines, q *hubsignals.ConfigQuestion, own bool) {
	switch {
	case own:
		out.addf("Datasource: the connection's own source")
	case q.Operation == hubsignals.ConfigSetUp:
		out.addf("New datasource: %s", quoted(q.Datasource))
	case q.DatasourceID == "":
		out.addf("Datasource, not saved: %s", quoted(q.Datasource))
	case q.Operation == hubsignals.ConfigSave && q.Replaces == nil:
		out.addf("New datasource: %s", quoted(q.Datasource))
	case q.Replaces != nil:
		out.addf("Datasource: %s", quoted(q.Datasource))
		name := "stays"
		if q.Replaces.NameChanged {
			name = "changes"
		}
		out.addf("It replaces %s. The name %s.", quoted(q.Replaces.Name), name)
		out.addf("Id: %s", quoted(q.DatasourceID))
		if q.Replaces.Incomplete {
			out.addf("Some saved values could not be read, so this may not show every change.")
		}
	default:
		out.addf("Saved datasource: %s", quoted(q.Datasource))
		out.addf("Id: %s", quoted(q.DatasourceID))
	}
}

// writeType names the product of the datasource, which is no setting, in the plugin's words, and the one that it was of
// where the Save gives it another.
func writeType(out *questionLines, q *hubsignals.ConfigQuestion) {
	if q.Type == nil {
		return
	}
	mark := ""
	changed := q.Replaces != nil && q.Replaces.TypeChanged
	if changed {
		mark = " (changed)"
	}
	out.addf("Type%s: %s", mark, quoted(q.Type.Name))
	if changed && q.Replaces.Type != nil {
		out.addf("was %s", quoted(q.Replaces.Type.Name))
	}
}

// writeDestinations says where the datasource sends, by the origins that the host read from its values, and then where the one that it replaces sent. An origin has a
// line of its own.
func writeDestinations(out *questionLines, q *hubsignals.ConfigQuestion) {
	// Where a sign-in goes is one origin, the one that the host holds its lease to, and no setting adds to it.
	if q.SendsTo != "" {
		out.addf("Sends to:")
		out.addOrigins([]string{q.SendsTo})
		writeMayName(out, q)
		return
	}
	named := false
	for _, setting := range q.Settings {
		named = writeDestination(out, q, "Sends to", setting) || named
	}
	if q.Replaces != nil {
		for _, old := range q.Replaces.Settings {
			if !slices.ContainsFunc(q.Settings, func(s hubsignals.QuestionSetting) bool { return s.Name == old.Name && s.Value == old.Value }) {
				writeDestination(out, q, "Sent until now to", old)
			}
		}
	}
	if !named && len(q.Settings) != 0 {
		out.addf("No address could be read from the settings.")
	}
	writeMayName(out, q)
}

// writeMayName names the settings with no address that was read which may still name one, as a host name does: where the traffic goes is in the open.
func writeMayName(out *questionLines, q *hubsignals.ConfigQuestion) {
	var names []string
	for _, setting := range q.Settings {
		at := slices.IndexFunc(q.Fields, func(f signals.SettingField) bool { return f.Name == setting.Name })
		if setting.URL || len(setting.URLOrigins) != 0 || setting.Value == "" || at >= 0 && (q.Fields[at].Type == signals.SettingBoolean || q.Fields[at].Type == signals.SettingInteger) {
			continue
		}
		name, _ := settingWords(q, setting)
		names = append(names, name)
	}
	if len(names) != 0 {
		out.addf("May also name an address: %s", strings.Join(names, ", "))
	}
}

// writeDestination writes where one setting's value sends, and answers whether it named an address or said that it could not.
func writeDestination(out *questionLines, q *hubsignals.ConfigQuestion, verb string, setting hubsignals.QuestionSetting) bool {
	switch {
	case len(setting.URLOrigins) != 0:
		out.addf("%s:", verb)
		out.addOrigins(setting.URLOrigins)
	case setting.URL:
		label, _ := settingWords(q, setting)
		out.addf("%s an address that cannot be named (%s)", verb, label)
	default:
		return false
	}
	return true
}

// settingWords is a setting as a person reads it: its name as the form gives it, and its value, quoted, or yes or no for a setting that is true or false.
func settingWords(q *hubsignals.ConfigQuestion, setting hubsignals.QuestionSetting) (string, string) {
	name, value := setting.Name, quoted(setting.Value)
	if at := slices.IndexFunc(q.Fields, func(f signals.SettingField) bool { return f.Name == setting.Name }); at >= 0 {
		name = cmp.Or(q.Fields[at].Display, name)
		if words, ok := map[string]string{"true": "yes", "false": "no"}[setting.Value]; ok && q.Fields[at].Type == signals.SettingBoolean {
			value = words
		}
	}
	return quoted(name), value
}

// writeSettings lists every setting, and beside a changed one what it was. Each line of a setting starts with the host's mark, so that no name of a plugin's passes for a
// line of the host's.
func writeSettings(out *questionLines, q *hubsignals.ConfigQuestion) {
	if len(q.Settings) == 0 && q.Replaces == nil {
		return
	}
	var old []hubsignals.QuestionSetting
	if q.Replaces != nil {
		old = q.Replaces.Settings
	}
	named := func(name string) func(hubsignals.QuestionSetting) bool {
		return func(s hubsignals.QuestionSetting) bool { return s.Name == name }
	}
	out.addf("Settings:")
	for _, setting := range q.Settings {
		at := slices.IndexFunc(old, named(setting.Name))
		mark := ""
		switch {
		case q.Replaces != nil && at < 0:
			mark = " (new)"
		case q.Replaces != nil && setting.Changed:
			mark = " (changed)"
		}
		label, value := settingWords(q, setting)
		out.addf("• %s%s: %s", label, mark, value)
		writeWarning(out, setting)
		if at >= 0 && setting.Changed {
			_, was := settingWords(q, old[at])
			out.addf("• was %s", was)
			writeWarning(out, old[at])
		}
	}
	for _, setting := range old {
		if !slices.ContainsFunc(q.Settings, named(setting.Name)) {
			label, value := settingWords(q, setting)
			out.addf("• Removed, %s: %s", label, value)
			writeWarning(out, setting)
		}
	}
}

// writeWarning marks a value that may not be what it looks like.
func writeWarning(out *questionLines, setting hubsignals.QuestionSetting) {
	if !strings.ContainsFunc(setting.Value, func(r rune) bool { return r >= utf8.RuneSelf }) {
		return
	}
	if len(setting.URLOrigins) != 0 {
		out.addf("WARNING: not all of this is plain ASCII.")
		return
	}
	out.addf("WARNING: not all of this is plain ASCII, and no address could be read from it.")
}

func writeCredential(out *questionLines, q *hubsignals.ConfigQuestion) {
	was := ""
	if old := q.Replaces; old != nil && old.SlotChanged {
		was = " (was none)"
		if old.CredentialSlot != "" {
			was = " (was " + quoted(old.CredentialSlot) + ")"
		}
	}
	if q.CredentialSlot == "" {
		// A test of values that are not saved says nothing of a token, which a passed test would be read to.
		if q.Operation == hubsignals.ConfigTest && q.DatasourceID == "" {
			out.addf("Sign-in: none%s. None is tested.", was)
			return
		}
		out.addf("Sign-in: none%s.", was)
		return
	}
	out.addf("Credential slot: %s%s", quoted(q.CredentialSlot), was)
	if len(q.Origins) == 0 {
		// A preview of another plugin's subject has no line to spare.
		if q.Receiver != nil {
			out.addf("The slot is pinned to no address.")
		} else {
			out.addf("The slot is pinned to no address: it goes where the settings say.")
		}
		return
	}
	out.addf("The plugin says it sends it only to:")
	out.addOrigins(q.Origins)
}

func writeDetail(out *questionLines, detail hubsignals.QuestionDetail) {
	// The window is the host's own words about its numbers, so that it reads as they do.
	if detail.Kind == hubsignals.DetailWindow {
		out.addf("Window: %s", detail.Value.Text)
		return
	}
	var label string
	switch detail.Kind {
	case hubsignals.DetailMetric:
		label = "Metric"
	case hubsignals.DetailLabel:
		label = "Label"
	case hubsignals.DetailMatcher:
		label = "Matching " + quoted(detail.Name)
	case hubsignals.DetailRecipe:
		label = "Recipe"
	case hubsignals.DetailEvaluator:
		label = "Evaluator"
	case hubsignals.DetailExpression:
		label = "Expression"
	case hubsignals.DetailParam:
		label = "Parameter " + quoted(detail.Name)
	case hubsignals.DetailSubject:
		label = "  " + quoted(detail.Name)
	default:
		label = quoted(string(detail.Kind))
	}
	cut := ""
	if detail.Value.Bytes > len(detail.Value.Text) {
		cut = fmt.Sprintf(" (cut: %d bytes in all)", detail.Value.Bytes)
	}
	out.addf("%s: %s%s", label, quoted(detail.Value.Text), cut)
}

// quoted is a text of a page or a plugin between quotes, cleaned and isolated.
func quoted(text string) string { return `"` + isolate + visible(text) + isolateEnd + `"` }

// visible is a text with every character that could hide, reorder or imitate written as its code point: controls (line breaks among them), format characters such as
// bidirectional overrides and zero-width ones, characters that draw nothing, spaces other than a single one between others, quotes of other kinds than the host's, and
// bytes that are no text. A quote and a backslash are escaped, so that no text ends its quotes or forges an escape.
func visible(text string) string {
	var out strings.Builder
	marks := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		marks++
		if !unicode.Is(unicode.Mn, r) {
			marks = 0
		}
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&out, `\x{%02X}`, text[i])
		case r == '"' || r == '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case r == ' ' && i > 0 && i+1 < len(text) && text[i-1] != ' ' && text[i+1] != ' ':
			out.WriteByte(' ')
		case drawsNothing(r) || looksLikeQuote(r) || marks > 2:
			fmt.Fprintf(&out, `\u{%04X}`, r)
		default:
			out.WriteRune(r)
		}
		i += size
	}
	return out.String()
}

// drawsNothing reports whether a character is not seen for what it is. A blank braille pattern is a symbol that looks like a space.
func drawsNothing(r rune) bool {
	return !unicode.IsGraphic(r) || unicode.IsSpace(r) || r == '\u2800' ||
		unicode.In(r, unicode.Zs, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
}

// looksLikeQuote reports whether a character could be taken for the quote that ends a text.
func looksLikeQuote(r rune) bool {
	return strings.ContainsRune("\u02ba\u02dd\u02ee\u05f4\u201c\u201d\u201e\u201f\u2033\u2036\u275d\u275e\u3003\u301d\u301e\u301f\uff02", r)
}

// questionLines are the lines of a question: its facts, and what explains them.
type questionLines struct{ lines, why []string }

func (q *questionLines) addf(format string, args ...any) {
	q.lines = append(q.lines, fmt.Sprintf(format, args...))
}

// explain adds a sentence that is no fact of the question.
func (q *questionLines) explain(sentence string) { q.why = append(q.why, sentence) }

// addOrigins gives each address a line of its own.
func (q *questionLines) addOrigins(origins []string) {
	for _, origin := range origins {
		q.lines = append(q.lines, visible(origin))
	}
}

// message is the lines as the message, the explanation after an empty line, and false, with no message, when they are more than [maxQuestionLines].
func (q *questionLines) message() (string, bool) {
	out := strings.Join(q.lines, "\n")
	if len(q.why) != 0 {
		out += "\n\n" + strings.Join(q.why, " ")
	}
	if questionSize(out) > maxQuestionLines {
		return "", false
	}
	return out, true
}

// columns is how wide a line is taken to be.
func columns(line string) int {
	width := 0
	for _, r := range line {
		width += runeColumns(r)
	}
	return width
}

// runeColumns takes a wide letter and everything that is not ASCII to be two columns. The host's own marks are none.
func runeColumns(r rune) int {
	switch {
	case string(r) == isolate || string(r) == isolateEnd:
		return 0
	case r >= utf8.RuneSelf || strings.ContainsRune(wideLetters, r):
		return wideColumns
	}
	return 1
}
