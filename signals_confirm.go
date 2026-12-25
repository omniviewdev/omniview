package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	hubsignals "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/promql/recipe"
)

const (
	// maxQuestionLines is the most lines of a question's message. A native dialog does not scroll, so a question that is longer would hide what it asks about: it is
	// not put, and is a no.
	maxQuestionLines = 48
	// spareQuestionLines is the room that a preview of another plugin's subject keeps, for a dialog that breaks a line
	// elsewhere than [questionColumns].
	spareQuestionLines = 3
	// questionColumns is where the host wraps a line of a message. It does not decide where a native dialog breaks one, whose font and width the host does not set: what
	// a person must see therefore comes before any text of a page or a plugin, and such text holds no space that a line could break at.
	questionColumns = 44
	// continuation starts each further line of a wrapped one, which no text can do: no text of a question holds a line break.
	continuation = "    ↪ "
	// isolate and isolateEnd are around each quoted text, so that letters written from right to left stay between its quotes (Unicode's first strong isolate).
	isolate, isolateEnd = "\u2068", "\u2069"
	// hardSpace is a space that no line breaks at.
	hardSpace = '\u00a0'
	// wideColumns is what a wide character counts for.
	wideColumns = 2
	// wideLetters are the ASCII characters that are about twice as wide as the others in a proportional font.
	wideLetters = "MWmw@%&"
	// maxRemovalTextBytes is the most of each text of a removal's question, which must be shown however long the texts are.
	maxRemovalTextBytes = 40
	// removalTailLines is the room that the names of a removal's readers leave for what follows them: how many more there are, and the closing sentence.
	removalTailLines = 5
)

// configApproverFor is who answers the questions of datasource settings: whoever answers those of credential grants. A development instance says yes to both, and every
// other puts both in the native dialog, one at a time between them. An instance with neither does nothing that asks.
func configApproverFor(grants plugin.GrantApprover) hubsignals.ConfigApprover {
	switch approver := grants.(type) {
	case autoApprover:
		return approver
	case *dialogApprover:
		return &signalsApprover{
			dialogs: approver, mu: sync.Mutex{}, refused: map[[sha256.Size]byte]time.Time{}, lastNo: map[string]time.Time{}, held: map[string]time.Time{},
		}
	}
	return nil
}

// ApproveConfig says yes for a development instance.
func (autoApprover) ApproveConfig(context.Context, hubsignals.ConfigQuestion) error { return nil }

// signalsApprover puts a question about datasource settings in the native dialog of the grants' approver, whose turn, window, clock, time limit and cool-down it uses.
// A page can make the host ask, so one dialog stands at a time and a second question is a no and is not kept. A no, or no answer in time, is remembered for a cool-down:
// the same question is not asked again, and after a second one of a plugin within a cool-down none of that plugin's questions is, since a page can change a question's
// text at will. Every failure is a no.
type signalsApprover struct {
	dialogs *dialogApprover

	mu sync.Mutex
	// refused is when each question that was refused may be put again.
	refused map[[sha256.Size]byte]time.Time
	// lastNo is when a question of a plugin was last refused, and held when a plugin's questions may be put again.
	lastNo, held map[string]time.Time
}

// ApproveConfig answers nil only when a person pressed the button that allows the question as it was shown, in time.
func (a *signalsApprover) ApproveConfig(ctx context.Context, question hubsignals.ConfigQuestion) error {
	title, message, fits := configQuestionText(question)
	if !fits {
		return hubsignals.ErrQuestionTooLong
	}
	if ctx.Err() != nil {
		return hubsignals.ErrNotConfirmed
	}
	return a.ask(ctx, question.Plugin, title, message)
}

func (a *signalsApprover) ask(ctx context.Context, plugin, title, message string) error {
	// The turn first: a no that came between a look at the cool-down and the turn would be asked about again.
	release, ok := a.dialogs.takeTurn()
	if !ok {
		return hubsignals.ErrNotConfirmed
	}
	asked := sha256.Sum256([]byte(title + "\n" + message))
	if a.coolingDown(plugin, asked) {
		release()
		return hubsignals.ErrAskedTooSoon
	}
	if a.dialogs.raise() != nil || ctx.Err() != nil {
		release()
		return hubsignals.ErrNotConfirmed
	}
	deadline := a.dialogs.now().Add(a.dialogs.timeout)
	// A question counts as one no of its plugin, whether its time was up or a person said it.
	counted := sync.OnceFunc(func() { a.countNo(plugin, asked) })
	decided := make(chan bool, 1)
	var once sync.Once
	answer := func(yes bool) func() {
		return func() {
			once.Do(func() {
				late := !a.dialogs.now().Before(deadline)
				if !yes || late {
					counted()
					// A dialog that stood past its time may be dismissed long after: the same question is not put at once then either.
					a.refuse(asked)
				}
				release()
				decided <- yes && !late
			})
		}
	}
	// Shown on a goroutine of its own: a platform whose dialog is modal returns from the call only when it is answered.
	failed := make(chan struct{})
	go func() {
		if a.dialogs.put(release, title, message, answer(true), answer(false)) != nil {
			close(failed)
		}
	}()
	// As for a grant, a dialog that the call gave up on stands, and keeps the turn until a person answers it.
	timer := time.NewTimer(a.dialogs.timeout)
	defer timer.Stop()
	select {
	case yes := <-decided:
		if yes && ctx.Err() == nil {
			return nil
		}
	case <-timer.C:
		counted()
	case <-failed:
	case <-ctx.Done():
	}
	return hubsignals.ErrNotConfirmed
}

func (a *signalsApprover) coolingDown(plugin string, asked [sha256.Size]byte) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.dialogs.now()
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
		if !now.Before(at.Add(a.dialogs.cooldown)) {
			delete(a.lastNo, refused)
		}
	}
	_, same := a.refused[asked]
	_, held := a.held[plugin]
	return same || held
}

// refuse keeps the question from being put again for a cool-down.
func (a *signalsApprover) refuse(asked [sha256.Size]byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refused[asked] = a.dialogs.now().Add(a.dialogs.cooldown)
}

// countNo remembers a no of a plugin's question, and holds all of the plugin's questions when it follows another within a cool-down.
func (a *signalsApprover) countNo(plugin string, asked [sha256.Size]byte) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.dialogs.now()
	until := now.Add(a.dialogs.cooldown)
	a.refused[asked] = until
	if at, ok := a.lastNo[plugin]; ok && now.Before(at.Add(a.dialogs.cooldown)) {
		a.held[plugin] = until
	}
	a.lastNo[plugin] = now
}

// configQuestionText is the title and the message of a question, in the host's words. What is asked, where it goes and with which credential come first; every text that
// a page or a plugin chose is quoted and cleaned ([visible]), no setting is cut, and a text that the hub cut says its whole length. It answers false, and no message,
// for a question that a dialog cannot show whole.
func configQuestionText(q hubsignals.ConfigQuestion) (string, string, bool) {
	title, asks := questionTitle(&q)
	message, fits := questionMessage(&q, asks)
	// A preview of another plugin's subject says more than any other question: its expression, which a recipe wrote, is
	// cut until the rest has room, and the question is refused only when nothing is left to cut.
	if q.Receiver != nil && (!fits || !withRoom(message)) {
		message, fits = cutToFit(q, asks, message, fits)
	}
	return title, message, fits
}

// minExpressionBytes is the least of an expression that a question keeps.
const minExpressionBytes = 40

// withRoom says whether a message leaves the lines that a preview keeps spare.
func withRoom(message string) bool {
	return strings.Count(message, "\n") < maxQuestionLines-spareQuestionLines
}

// cutToFit is the question with the longest cut of its expression that leaves the spare lines, and where none does, the
// longest that the question fits with. A question that no cut fits is returned as it was given.
func cutToFit(q hubsignals.ConfigQuestion, asks, message string, fits bool) (string, bool) {
	at := slices.IndexFunc(q.Details, func(d hubsignals.QuestionDetail) bool { return d.Kind == hubsignals.DetailExpression })
	if at < 0 || len(q.Details[at].Value.Text) <= minExpressionBytes {
		return message, fits
	}
	shown := q
	render := func(limit int) (string, bool) {
		shown.Details = cutExpression(q.Details, limit)
		return questionMessage(&shown, asks)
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

func questionMessage(q *hubsignals.ConfigQuestion, asks string) (string, bool) {
	out := &questionLines{lines: nil}
	if q.Receiver != nil {
		// The dialog's title names Omniview, and this question needs its lines.
		out.addf("A page asks to %s.", asks)
	} else {
		out.addf("A page of Omniview asks to %s.", asks)
	}
	switch {
	case q.Binding != nil:
		writeBinding(out, q)
	case q.Operation == hubsignals.ConfigDelete:
		writeRemoval(out, q)
	default:
		writeQuestion(out, q)
	}
	out.addf("")
	out.addf("Allow it only if you asked for it yourself.")
	return out.wrapped()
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

func questionTitle(q *hubsignals.ConfigQuestion) (string, string) {
	switch q.Operation {
	case hubsignals.ConfigSave:
		if q.Replaces != nil {
			return "Replace a datasource?", "replace a datasource"
		}
		return "Save a new datasource?", "save a new datasource"
	case hubsignals.ConfigDelete:
		return "Delete a datasource?", "delete a datasource"
	case hubsignals.ConfigTest:
		return "Test a datasource?", "test a datasource"
	case hubsignals.ConfigDiscover:
		return "Read label values?", "read the values of a label"
	case hubsignals.ConfigPreview:
		return "Run a query preview?", "run a query preview"
	case hubsignals.ConfigBind:
		return "Share resource names with a plugin?", "send the names of one connection's resources to a plugin"
	case hubsignals.ConfigSendSignIn:
		return "Send " + shortened(q.SignIn.Name) + " to " + sentTo(q) + "?", "test a datasource with a saved sign-in"
	case hubsignals.ConfigSetUp:
		return "Add a datasource?", "add a datasource"
	}
	return "Change datasource settings?", "change datasource settings"
}

// sentTo is the host and port that the sign-in goes to, which the message says with their scheme.
func sentTo(q *hubsignals.ConfigQuestion) string {
	_, host, _ := strings.Cut(q.SendsTo, "://")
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
	out.addf("  %s, saved %s", quoted(signIn.Type), signIn.Created.UTC().Format(time.DateOnly))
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
		if message, fits := out.wrapped(); !fits || strings.Count(message, "\n") >= maxQuestionLines-removalTailLines {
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
		out.addf("Plugin: %s, id %s", quoted(q.PluginName), quoted(q.Plugin))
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
		out.addf("Settings that are not saved: %s", quoted(q.Datasource))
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
	out.addf("Type%s: %s, id %s", mark, quoted(q.Type.Name), quoted(q.Type.ID))
	if changed && q.Replaces.Type != nil {
		out.addf("   was %s, id %s", quoted(q.Replaces.Type.Name), quoted(q.Replaces.Type.ID))
	}
}

// writeDestinations says where the datasource sends, by the origins that the host read from its values, and then where the one that it replaces sent. An origin comes
// before the name of its setting, which is the plugin's text.
func writeDestinations(out *questionLines, q *hubsignals.ConfigQuestion) {
	// Where a sign-in goes is one origin, the one that the host holds its lease to, and no setting adds to it.
	if q.SendsTo != "" {
		out.addf("It sends to:")
		out.addOrigins([]string{q.SendsTo})
		return
	}
	named := false
	for _, setting := range q.Settings {
		named = writeDestination(out, "It sends to", setting) || named
	}
	if q.Replaces != nil {
		for _, old := range q.Replaces.Settings {
			if !slices.ContainsFunc(q.Settings, func(s hubsignals.QuestionSetting) bool { return s.Name == old.Name && s.Value == old.Value }) {
				writeDestination(out, "Until now it sent to", old)
			}
		}
	}
	switch {
	case !named && len(q.Settings) != 0:
		out.addf("No address could be read from the settings, which are below.")
	// A setting with no address that was read may still name one, as a host name does.
	case slices.ContainsFunc(q.Settings, func(s hubsignals.QuestionSetting) bool { return !s.URL && len(s.URLOrigins) == 0 }):
		out.addf("Other settings may also name an address.")
	}
}

// writeDestination writes where one setting's value sends, and answers whether it named an address or said that it could not.
func writeDestination(out *questionLines, verb string, setting hubsignals.QuestionSetting) bool {
	switch {
	case len(setting.URLOrigins) != 0:
		out.addf("%s:", verb)
		out.addOrigins(setting.URLOrigins)
		out.addf("  (setting %s)", quoted(setting.Name))
	case setting.URL:
		out.addf("%s an address that cannot be named (setting %s)", verb, quoted(setting.Name))
	default:
		return false
	}
	return true
}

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
		out.addf(" %s%s = %s", quoted(setting.Name), mark, quoted(setting.Value))
		writeWarning(out, setting)
		if at >= 0 && setting.Changed {
			out.addf("   was %s", quoted(old[at].Value))
			writeWarning(out, old[at])
		}
	}
	for _, setting := range old {
		if !slices.ContainsFunc(q.Settings, named(setting.Name)) {
			out.addf("Removed: %s = %s", quoted(setting.Name), quoted(setting.Value))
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
		out.addf("   WARNING: not all of this is plain ASCII.")
		return
	}
	out.addf("   WARNING: not all of this is plain ASCII, and no address could be read from it.")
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
			out.addf("Credential: none%s. No credential is sent. None is tested.", was)
			return
		}
		out.addf("Credential: none%s. No credential is sent.", was)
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
// bytes that are no text. A quote and a backslash are escaped, so that no text ends its quotes or forges an escape. The spaces that are left are ones that no line
// breaks at.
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
			out.WriteRune(hardSpace)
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

type questionLines struct{ lines []questionLine }

type questionLine struct {
	text string
	// origin marks a line that is one address, which is broken only after a dot: a break anywhere else could make its end read as another host.
	origin bool
}

func (q *questionLines) addf(format string, args ...any) {
	q.lines = append(q.lines, questionLine{text: fmt.Sprintf(format, args...), origin: false})
}

// addOrigins gives each address a line of its own.
func (q *questionLines) addOrigins(origins []string) {
	for _, origin := range origins {
		q.lines = append(q.lines, questionLine{text: "  " + visible(origin), origin: true})
	}
}

// wrapped is the lines as the message, each cut into lines of at most [questionColumns], and false, with no message, when they are more than [maxQuestionLines].
func (q *questionLines) wrapped() (string, bool) {
	var out []string
	for _, entry := range q.lines {
		line, prefix, open := entry.text, "", false
		for {
			end := lineEnd(prefix, line, entry.origin)
			part := line[:end]
			if open {
				part = isolate + part
			}
			// An isolation ends with its line, and starts again on the next.
			if open = strings.LastIndex(part, isolate) > strings.LastIndex(part, isolateEnd); open {
				part += isolateEnd
			}
			if out = append(out, prefix+part); len(out) > maxQuestionLines {
				return "", false
			}
			if line = line[end:]; line == "" {
				break
			}
			prefix = continuation
		}
	}
	return strings.Join(out, "\n"), true
}

// lineEnd is how much of line goes on one line after prefix: after a space where there is one that leaves at least half a line, and else where the line is full. An
// address is broken after its last dot that fits, and where the line is full only for a label that is longer than a line. It reads no further than that.
func lineEnd(prefix, line string, origin bool) int {
	width, space, dot := columns(prefix), 0, 0
	for i, r := range line {
		if width += runeColumns(r); width > questionColumns {
			switch {
			case origin && dot != 0:
				return dot
			case !origin && space > i/2:
				return space
			}
			return i
		}
		switch r {
		case ' ':
			space = i + 1
		case '.':
			dot = i + 1
		}
	}
	return len(line)
}

// columns is how wide a line is taken to be.
func columns(line string) int {
	width := 0
	for _, r := range line {
		width += runeColumns(r)
	}
	return width
}

// runeColumns takes a wide letter and everything that is not ASCII to be two columns, since the host cannot measure what a dialog draws. The host's own marks are not.
func runeColumns(r rune) int {
	switch {
	case r == hardSpace:
		return 1
	case string(r) == isolate || string(r) == isolateEnd:
		return 0
	case r >= utf8.RuneSelf || strings.ContainsRune(wideLetters, r):
		return wideColumns
	}
	return 1
}
