package viewdata

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The schema arm answers the bindings of the source schema: the schema of a type of a connection, or of one field of it. It owns no schema. The resource catalog resolves it
// (SchemaOwner), and the arm shares what the catalog said: one upstream for each key, so that every reader of a binding is told one read, and a read again only when the plugin's
// catalog changes revision. A list never opens a schema binding: the arm reads when a view of it is opened, and only then.

const (
	// KindSchema is the kind of the event that tells a window the answer of a schema binding. Every event of the arm has it. An event tells the answer whole, or tells no answer and
	// only the state: an answer is replaced and never patched, so that there are no changes to keep in order.
	KindSchema = "schema"

	// SchemaRefreshInterval is the least time between two reads that readers ask for: a read of the upstream that began within it, and did not fail, serves a reader that asks.
	SchemaRefreshInterval = 5 * time.Second

	// MaxSchemaBytes is the largest projected answer that fits one delivery batch with its control and state.
	MaxSchemaBytes = BatchBytes - ControlBytes - StateBytes

	// schemaMode is what Opened says of a view of the arm: the snapshot, and the updates that follow it.
	schemaMode = "snapshotAndUpdates"
)

// SchemaPayload is what the schema arm tells a window: the one answer that the binding names. A binding with no path asks for the whole type, and the answer carries the document
// that the editor draws; a binding with a path asks for one field, and the answer carries the field and the fields below it.
type SchemaPayload struct {
	// Type is the resource type that the answer is of.
	Type string `json:"type"`
	// Target is the representation of the type that the schema is the schema of.
	Target resourcev2.SchemaTarget `json:"target"`
	// Observation names this read of the schema: two reads that find the same schema in the same state have the same observation.
	Observation string `json:"observation"`
	// Status says what the catalog found.
	Status SchemaStatus `json:"status"`
	// Code is the reviewed machine code of a status that is not available.
	Code string `json:"code,omitempty"`
	// SchemaRevision is the revision that the plugin gave the schema.
	SchemaRevision string `json:"schemaRevision,omitempty"`
	// Dialect is the dialect that the plugin wrote the schema in.
	Dialect string `json:"dialect,omitempty"`
	// Root names the definition of the document that the whole type starts at. A binding with a path has none.
	Root string `json:"root,omitempty"`
	// Document is the host-rendered draft-07 document of the whole type. A binding with a path has none.
	Document *SchemaDocument `json:"document,omitempty"`
	// Field describes the field that the path names, as the catalog lists it among the fields of its parent. The whole type has none.
	Field *resourcecatalog.FieldInfo `json:"field,omitempty"`
	// Fields are the fields one tier below the path. A binding with no path has none.
	Fields []resourcecatalog.FieldInfo `json:"fields,omitempty"`
	// Overlay says what the host can check for the type, and what the plugin declares natively. A binding with no path has none.
	Overlay *resourcecatalog.TypeOverlay `json:"overlay,omitempty"`
	// Truncated says that the catalog listed some of the fields below the path and not all, and TruncationReason is the bound it met.
	Truncated        bool   `json:"truncated,omitempty"`
	TruncationReason string `json:"truncationReason,omitempty"`
}

// SchemaDocument is the document of the whole type, rendered for the editor.
type SchemaDocument struct {
	// DocumentID is the digest of the document, hex.
	DocumentID string `json:"documentId"`
	// Schema is the document, as JSON.
	Schema json.RawMessage `json:"schema"`
}

// SchemaOwner is the owner of the schemas that the arm shares: the resource catalog of the host. The arm decides nothing about what a caller may reach: the owner admits the
// caller, reads under a principal of the upstream's own, and says when to read again.
type SchemaOwner interface {
	// Admit asks the host whether the caller of ctx may read the schema that the binding names. It answers the context of the admitted call, which carries the request that names the
	// caller, as every admission of the host does. The arm asks it of every reader when it opens a view and when it calls, and of the window that is to be told an answer, at
	// every hand-off, with the context that the reader opened its view with. A refusal is the host's own error.
	Admit(ctx context.Context, binding SchemaBinding) (context.Context, error)
	// Reader makes what reads the binding for an audience. ctx is the context of the reader whose open makes it: it ends with that call, and the reader outlives it, so the owner
	// reads under a principal of its own, as the audience's class says, and never as the reader whose window may close first.
	Reader(ctx context.Context, audience access.Audience, binding SchemaBinding) (SchemaReader, error)
}

// SchemaReader reads one binding for one audience.
type SchemaReader interface {
	// Read resolves the schema now. ctx ends when the upstream closes. It returns the answer, with the status the catalog found, or an error when the catalog made no answer.
	Read(ctx context.Context) (SchemaPayload, error)
	// Current checks the generation and route authority captured by Read at hand-off, without making a provider call.
	Current() bool
	// Follow calls changed on a catalog revision and retired when the authority of a read ends. It starts before the first read.
	Follow(changed, retired func()) func()
	// Close lets go of what the reader holds. It is called once, after the stop of Follow.
	Close()
}

// SchemaOption says how an arm differs from the host's: a test of what is told when moves the clock.
type SchemaOption func(*SchemaArm)

// WithSchemaClock sets the time that the arm reads.
func WithSchemaClock(now func() time.Time) SchemaOption {
	return func(a *SchemaArm) { a.now = now }
}

// WithSchemaAfter sets the timer that arms the pause of a hidden panel, so that a test counts the timers that the arm sets.
func WithSchemaAfter(afterFunc func(time.Duration, func()) func() bool) SchemaOption {
	return func(a *SchemaArm) { a.after = afterFunc }
}

// WithSchemaLimit sets the most JSON bytes that one answer holds.
func WithSchemaLimit(most int) SchemaOption {
	return func(a *SchemaArm) { a.limit = min(most, MaxSchemaBytes) }
}

// SchemaArm is the arm of the data plane that reads schemas: the bindings of the source schema. It keeps one upstream for each key, which holds the one answer that every reader of
// the key shares, and one view for each reader, which tells its window that answer on the one delivery of the window.
//
// LOCKS. The arm's lock before an upstream's before a view's. Nothing holds one of them across a call of the owner, an admission or the delivery. A view takes the upstream's
// current answer before it takes its own lock, and the upstream tells its views after it lets go of its own.
type SchemaArm struct {
	owner    SchemaOwner
	delivery *Delivery
	now      func() time.Time
	// after arms the pause of a panel that is hidden ([Hidden]).
	after func(time.Duration, func()) func() bool
	// limit is the most JSON bytes that one answer holds.
	limit int

	mu        sync.Mutex
	upstreams map[Key]*schemaUpstream
	views     map[string]*schemaView
}

var _ Arm = (*SchemaArm)(nil)

// NewSchemaArm makes the arm over an owner of schemas. Every view tells its window on the delivery that it is given, which is the one delivery of every arm.
func NewSchemaArm(owner SchemaOwner, delivery *Delivery, options ...SchemaOption) *SchemaArm {
	a := &SchemaArm{
		owner: owner, delivery: delivery, now: time.Now, after: AfterFunc, limit: MaxSchemaBytes,
		mu: sync.Mutex{}, upstreams: make(map[Key]*schemaUpstream), views: make(map[string]*schemaView),
	}
	for _, option := range options {
		option(a)
	}
	return a
}

// Sources are the sources of bindings that the arm reads.
func (*SchemaArm) Sources() []Source { return []Source{SourceSchema} }

// Upstreams says how many upstreams the arm holds now: one for each key that a reader holds.
func (a *SchemaArm) Upstreams() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.upstreams)
}

func schemaNotFound() error { return resourcev2.NewError(codeNotFound, "Source view not found.") }

func (*SchemaArm) caller(ctx context.Context) (invocation.Request, access.Audience, error) {
	request, ok := invocation.FromContext(ctx)
	if !ok || !request.OwnedBy(ctx) {
		var none access.Audience
		return request, none, resourcev2.NewError(codeForbidden, "Schema views require an admitted original principal.")
	}
	return request, access.AudienceOf(request.Principal()), nil
}

// Open opens a view of a schema binding for the caller. The caller is admitted for the binding with its own principal before it joins anything, whether it makes the upstream or
// joins the one that a reader of its audience holds, and the key keeps every audience apart.
func (a *SchemaArm) Open(ctx context.Context, binding Binding, reader Reader) (Opened, error) {
	var opened Opened
	b, ok := binding.(SchemaBinding)
	if !ok {
		return opened, resourcev2.NewError(codeUnsupported, "The schema arm reads the bindings of the source \"schema\" only.")
	}
	if reader.TargetID != "" || reader.ExpectedProvider != nil || reader.ExpectedAuthority != nil {
		return opened, resourcev2.NewError(codeInvalid, "A schema binding holds no resolved target: its request names no \"targetId\", \"expectedProvider\" or \"expectedAuthority\".")
	}
	admitted, err := a.owner.Admit(ctx, b)
	if err != nil {
		return opened, err
	}
	request, audience, err := a.caller(admitted)
	if err != nil {
		return opened, err
	}
	if a.delivery.Retired(request.Principal().Owner()) {
		return opened, schemaNotFound()
	}
	key, err := KeyOf(audience, b, graphquery.DetailTrimmed)
	if err != nil {
		return opened, err
	}
	view, err := a.attach(admitted, request.Principal().Owner(), audience, key, b)
	if err != nil {
		return opened, err
	}
	opened.ViewID, opened.Mode, opened.PullCursor = view.id, schemaMode, view.cursors.Current
	return opened, nil
}

// attach gives the caller a view of the upstream of the key, which it makes when no reader holds one. The owner makes what reads, under no lock, and the arm keeps the one that
// was inserted first: a reader that lost the race closes what it made and joins.
func (a *SchemaArm) attach(ctx context.Context, owner string, audience access.Audience, key Key, binding SchemaBinding) (*schemaView, error) {
	var made *schemaUpstream
	a.mu.Lock()
	upstream := a.upstreams[key]
	if upstream == nil {
		a.mu.Unlock()
		reader, err := a.owner.Reader(ctx, audience, binding)
		if err != nil {
			return nil, err
		}
		made = newSchemaUpstream(a, key, binding, reader)
		a.mu.Lock()
		upstream = a.upstreams[key]
	}
	if err := a.delivery.TakeView(owner); err != nil {
		a.mu.Unlock()
		made.discard()
		return nil, err
	}
	if upstream == nil {
		upstream = made
		a.upstreams[key] = made
	}
	view := a.addViewLocked(ctx, upstream, owner, binding)
	a.mu.Unlock()
	if upstream == made {
		made.start()
	} else {
		made.discard()
	}
	if a.delivery.Retired(owner) || ctx.Err() != nil {
		a.end(view, false)
		return nil, schemaNotFound()
	}
	return view, nil
}

func (a *SchemaArm) addViewLocked(opened context.Context, upstream *schemaUpstream, owner string, binding SchemaBinding) *schemaView {
	v := &schemaView{
		id: uuid.NewString(), owner: owner, arm: a, upstream: upstream, binding: binding, held: context.WithoutCancel(opened),
		cursors: Cursors{Current: rand.Text(), Next: ""}, detached: atomic.Bool{},
		mu: sync.Mutex{}, closed: false, unsubscribed: false, synced: false, hidden: new(Hidden), revision: 0, generation: "", sequence: 0,
		opening: false, resetPending: false, invalidated: false, again: false, draining: false, refused: false, denied: false,
		toldPayload: 0, toldFinding: 0, toldDegraded: false,
	}
	a.views[v.id] = v
	upstream.addView(v)
	return v
}

// lookup is the view of the caller with the id. A view that is not the caller's, and one that does not exist, are not found alike.
func (a *SchemaArm) lookup(ctx context.Context, id string) (*schemaView, bool) {
	a.mu.Lock()
	v := a.views[id]
	a.mu.Unlock()
	if v == nil {
		return nil, false
	}
	// The caller is the one that opened the view when the principal of its call is the principal that its open was admitted for. A foreign id reveals no more than an absent one, even
	// to a caller that the host would refuse: nothing is asked of the host before this.
	opener, ok := invocation.FromContext(v.held)
	if !ok || !opener.OwnedBy(ctx) {
		return nil, false
	}
	return v, true
}

func (a *SchemaArm) viewOf(ctx context.Context, id string) (*schemaView, error) {
	v, ok := a.lookup(ctx, id)
	if !ok {
		return nil, schemaNotFound()
	}
	return v, nil
}

// admitted asks the host about the caller of a call that reads or tells. A caller that the host refuses is retired alone, with its views of the upstream: what it was told stays
// told, and nothing more is. The upstream stays for the readers that remain.
func (a *SchemaArm) admitted(ctx context.Context, v *schemaView) error {
	_, err := a.owner.Admit(ctx, v.binding)
	if err != nil {
		v.upstream.retireOwner(v.owner)
	}
	return err
}

// Sync tells the view's window the answer again, as a new delivery: a window that is new, that lost the sequence of its events or that was reset is made whole.
func (a *SchemaArm) Sync(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, id)
	if err != nil {
		return err
	}
	if err = a.admitted(ctx, v); err != nil {
		return err
	}
	if !v.sync() {
		return schemaNotFound()
	}
	a.delivery.Cancel(v)
	v.notify()
	return nil
}

// Refresh reads the upstream of the view again, once for every reader of it. A read that began within [SchemaRefreshInterval] and did not fail serves the reader that asks.
func (a *SchemaArm) Refresh(ctx context.Context, id string) error {
	v, err := a.viewOf(ctx, id)
	if err != nil {
		return err
	}
	if err = a.admitted(ctx, v); err != nil {
		return err
	}
	v.upstream.readAgain()
	return nil
}

// Visible tells the host that the view's panel is shown or hidden. A panel that stays hidden for [HiddenPause] has its view closed as the reader's own close does, with nothing told: the
// upstream, and its follow of the catalog, go with its last view. A reader that is shown again after that asks for a view again: the view that it held is not found.
func (a *SchemaArm) Visible(ctx context.Context, id string, visible bool) error {
	v, err := a.viewOf(ctx, id)
	if err != nil {
		return err
	}
	if visible {
		if !v.hidden.Show() {
			return schemaNotFound()
		}
		return nil
	}
	v.hidden.Hide(a.after, func() { a.end(v, false) })
	return nil
}

// Close closes the view. A view that is not the caller's, or does not exist, is no error and no effect.
func (a *SchemaArm) Close(ctx context.Context, id string) error {
	if v, ok := a.lookup(ctx, id); ok {
		a.end(v, false)
	}
	return nil
}

// RetireOwner closes every view of an owner whose window is gone. Nothing is told: there is nobody to tell. A nil arm holds no views.
func (a *SchemaArm) RetireOwner(owner string) {
	if a == nil {
		return
	}
	a.delivery.Retire(owner)
	for _, v := range a.viewsOf(owner) {
		a.end(v, false)
	}
}

// Resync asks every view of the owner to build its delivery again: the window was not told what they made while it could not be reached. A nil arm holds no views.
func (a *SchemaArm) Resync(owner string) {
	if a == nil {
		return
	}
	for _, v := range a.viewsOf(owner) {
		if v.reset(false) {
			a.delivery.Cancel(v)
			v.notify()
		}
	}
}

// Announce asks every view of the owner to tell its window its state again: what the budget of the window says of its views changed. A nil arm holds no views.
func (a *SchemaArm) Announce(owner string) {
	if a == nil {
		return
	}
	for _, v := range a.viewsOf(owner) {
		v.notify()
	}
}

func (a *SchemaArm) viewsOf(owner string) []*schemaView {
	a.mu.Lock()
	defer a.mu.Unlock()
	var views []*schemaView
	for _, v := range a.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	return views
}

// end takes the view out of the arm and its upstream, and closes the upstream when no reader is left. A retired view is told why, once, by a control that outlives it.
func (a *SchemaArm) end(v *schemaView, refused bool) {
	if !v.finish(refused) {
		return
	}
	a.delivery.Cancel(v)
	a.mu.Lock()
	delete(a.views, v.id)
	a.delivery.ReleaseView(v.owner)
	upstream := v.upstream
	last := upstream.removeView(v)
	if last && a.upstreams[upstream.key] == upstream {
		delete(a.upstreams, upstream.key)
	}
	a.mu.Unlock()
	if last {
		upstream.close()
	}
	if refused {
		v.notify()
	}
}

// schemaAnswer is what the upstream holds of what the catalog said. It is never changed: a read that finds something else replaces it.
type schemaAnswer struct {
	// payload is the answer of the last read that made one, and nil before the first. Every reader is told this one value.
	payload *SchemaPayload
	// text is the payload as JSON: the form answers are compared by, and the bytes the window is charged for.
	text []byte
	// payloadVersion counts the answers that differ. A reader that was told a version is not told it again.
	payloadVersion uint64
	// finding is what the catalog said of the last read, and findingVersion counts the findings that differ.
	finding        SchemaFinding
	findingVersion uint64
	// asOf is when the last read that made an answer ended.
	asOf time.Time
}

// schemaUpstream is what a key holds: the owner's reader of the binding, the one answer, and the views that are told it.
type schemaUpstream struct {
	arm     *SchemaArm
	key     Key
	binding SchemaBinding
	reader  SchemaReader
	ctx     context.Context
	cancel  context.CancelFunc

	mu      sync.Mutex
	views   map[string]*schemaView
	answer  schemaAnswer
	stop    func()
	closed  bool
	started bool
	// owed says that a read is wanted, and running that the goroutine that reads is alive: one read runs at a time, and one is owed.
	owed, running bool
	// reading excludes joins while the failed upstream's retry is already in progress.
	reading bool
	// epoch fences an in-flight read against catalog changes and retirement, including a return to an earlier revision.
	epoch uint64
	// readStarted is when the last read began.
	readStarted time.Time
	// redeliver says that the next answer is told though it equals the last: a read failed since. While nothing of the kind happened (a refresh in steady state included) an equal answer is told to nobody.
	redeliver bool
}

var _ Admitter = (*schemaUpstream)(nil)

func newSchemaUpstream(a *SchemaArm, key Key, binding SchemaBinding, reader SchemaReader) *schemaUpstream {
	ctx, cancel := context.WithCancel(context.Background())
	pending := schemaAnswer{
		payload: nil, text: nil, payloadVersion: 0, finding: SchemaFinding{Pending: true, Status: "", Code: "", Truncation: ""}, findingVersion: 0, asOf: time.Time{},
	}
	return &schemaUpstream{
		arm: a, key: key, binding: binding, reader: reader, ctx: ctx, cancel: cancel,
		mu: sync.Mutex{}, views: make(map[string]*schemaView), answer: pending, stop: nil, closed: false, started: false, owed: false, running: false,
		reading: false, epoch: 0, readStarted: time.Time{}, redeliver: false,
	}
}

// discard lets go of an upstream that no reader holds and that never started. It is no error to discard nothing.
func (u *schemaUpstream) discard() {
	if u != nil {
		u.close()
	}
}

// start follows the catalog and owes the first read.
func (u *schemaUpstream) start() {
	stop := u.reader.Follow(u.changed, u.retired)
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		stop()
		return
	}
	u.stop, u.started = stop, true
	u.owedLocked()
	u.mu.Unlock()
}

func (u *schemaUpstream) addView(v *schemaView) {
	u.mu.Lock()
	u.views[v.id] = v
	if u.started && !u.reading && u.failedLocked() {
		u.owedLocked()
	}
	u.mu.Unlock()
}

// removeView takes the view out of the upstream, and says that it was the last.
func (u *schemaUpstream) removeView(v *schemaView) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.views, v.id)
	return len(u.views) == 0
}

func (u *schemaUpstream) close() {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	u.closed, u.owed = true, false
	stop := u.stop
	u.mu.Unlock()
	u.cancel()
	if stop != nil {
		stop()
	}
	u.reader.Close()
}

// retired invalidates the cached answer, any in-flight read and every queued delivery in one critical section.
// The new delivery begins with unavailable, even when a replacement authority answers before the view can drain.
func (u *schemaUpstream) retired() {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return
	}
	u.epoch++
	u.owed = false
	u.answer.clear(SchemaUnavailable)
	var views []*schemaView
	for _, v := range u.views {
		if v.reset(true) {
			views = append(views, v)
		}
	}
	u.mu.Unlock()
	for _, v := range views {
		u.arm.delivery.Cancel(v)
		v.notify()
	}
}

func (a *schemaAnswer) clear(status SchemaStatus) {
	a.payload, a.text, a.asOf = nil, nil, time.Time{}
	a.finding = SchemaFinding{Pending: false, Status: status, Code: "", Truncation: ""}
	a.findingVersion++
}

func (u *schemaUpstream) failedLocked() bool {
	f := u.answer.finding
	return !f.Pending && f.Status != SchemaAvailable && f.Status != SchemaAbsent
}

// changed is the owner telling the upstream that the catalog changed revision: a read is owed.
func (u *schemaUpstream) changed() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.closed && u.started {
		u.epoch++
		u.owedLocked()
	}
}

// readAgain owes a read for a reader that asks, unless a read that began recently and did not fail serves it.
func (u *schemaUpstream) readAgain() {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	if !u.failedLocked() && !u.readStarted.IsZero() && u.arm.now().Sub(u.readStarted) < SchemaRefreshInterval {
		return
	}
	u.owedLocked()
}

// owedLocked owes a read, and starts the goroutine that reads when none is alive. No goroutine and no timer stays while nothing is owed.
func (u *schemaUpstream) owedLocked() {
	u.owed = true
	if !u.running {
		u.running = true
		go u.run()
	}
}

// run reads while a read is owed, one at a time, and ends when none is.
func (u *schemaUpstream) run() {
	for {
		u.mu.Lock()
		if u.closed || !u.owed {
			u.running = false
			u.mu.Unlock()
			return
		}
		u.owed, u.reading = false, true
		u.readStarted = u.arm.now()
		epoch := u.epoch
		u.mu.Unlock()
		payload, err := u.reader.Read(u.ctx)
		u.finish(epoch, payload, err)
	}
}

// finish keeps what a read said, and tells the views what changed. An answer that equals the one the upstream holds, by the bytes of its JSON, is told to nobody, unless a read failed since.
func (u *schemaUpstream) finish(epoch uint64, payload SchemaPayload, readErr error) {
	var text []byte
	// Measure the final projection, not just the document. Avoid encoding an ID that alone cannot fit.
	over := readErr == nil && payload.Target.Representation != nil && len(payload.Target.Representation.ID) > u.arm.limit
	if readErr == nil && !over {
		text, readErr = jsonv2.Marshal(payload)
		over = len(text) > u.arm.limit
	}
	now := u.arm.now()
	u.mu.Lock()
	u.reading = false
	if u.closed || epoch != u.epoch || u.ctx.Err() != nil {
		u.mu.Unlock()
		return
	}
	finding := SchemaFinding{Pending: false, Status: "", Code: resourcev2.ErrorCode(readErr), Truncation: ""}
	if over {
		u.answer.clear(SchemaLimit)
		finding = u.answer.finding
	} else if readErr == nil {
		finding = SchemaFinding{Pending: false, Status: payload.Status, Code: payload.Code, Truncation: payload.TruncationReason}
		if u.answer.payload == nil || u.redeliver || !bytes.Equal(u.answer.text, text) {
			u.answer.payload, u.answer.text = &payload, text
			u.answer.payloadVersion++
		}
		u.answer.asOf, u.redeliver = now, false
	} else {
		u.redeliver = true
	}
	if finding != u.answer.finding {
		u.answer.finding = finding
		u.answer.findingVersion++
	}
	views := make([]*schemaView, 0, len(u.views))
	for _, v := range u.views {
		views = append(views, v)
	}
	u.mu.Unlock()
	for _, v := range views {
		v.notify()
	}
}

// AdmitDelivery asks the host again whether the window that is to be told an answer may be told it, with the context that the window's reader opened its view with. A window the
// host refuses is retired alone, with its views of the upstream, and told nothing. It is the upstream's answer to the delivery of a view ([Admitter]).
func (u *schemaUpstream) AdmitDelivery(owner string) bool {
	held := u.heldOf(owner)
	if held == nil {
		return false
	}
	if _, err := u.arm.owner.Admit(held, u.binding); err != nil {
		u.retireOwner(owner)
		return false
	}
	return u.reader.Current()
}

// heldOf is the context that a live view of the owner opened with, and nil when the owner has none.
func (u *schemaUpstream) heldOf(owner string) context.Context {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, v := range u.views {
		if v.owner == owner {
			return v.held
		}
	}
	return nil
}

// retireOwner ends the views that an owner holds of the upstream, because the host refuses it. Each is told that it is refused, in the host's own word, and never what the host said
// of why.
func (u *schemaUpstream) retireOwner(owner string) {
	u.mu.Lock()
	var views []*schemaView
	for _, v := range u.views {
		if v.owner == owner {
			views = append(views, v)
		}
	}
	u.mu.Unlock()
	for _, v := range views {
		u.arm.end(v, true)
	}
}

// schemaView is the view of one reader of an upstream. It tells its window the upstream's answer, in order and on the one delivery of the window, from a goroutine that lives only
// while something is owed.
type schemaView struct {
	id, owner string
	arm       *SchemaArm
	upstream  *schemaUpstream
	binding   SchemaBinding
	// held is the context the reader opened the view with, without its end: what the host is asked about the reader's principal later.
	held     context.Context
	cursors  Cursors
	detached atomic.Bool

	mu           sync.Mutex
	closed       bool
	unsubscribed bool
	synced       bool
	hidden       *Hidden
	revision     uint64
	generation   string
	sequence     uint64
	// opening says that the next event begins a delivery: it tells the state and the answer whole.
	opening bool
	// resetPending says that the window is to be told to build the view again before anything else.
	resetPending bool
	// invalidated precedes any replacement answer in the next delivery.
	invalidated bool
	// again says that something happened after the view last looked at what is owed. draining says that a goroutine is telling.
	again, draining bool
	// refused says that the host refused the reader and retired the view, and denied that the window was told so.
	refused, denied bool
	// What the window has been told of the upstream's answer in this delivery.
	toldPayload, toldFinding uint64
	toldDegraded             bool
}

var _ View = (*schemaView)(nil)

// ID names the view.
func (v *schemaView) ID() string { return v.id }

// Owner is the window the view tells.
func (v *schemaView) Owner() string { return v.owner }

// Cursors are the private pull cursors of the view's page. The window's queue reads and advances them under its lock.
func (v *schemaView) Cursors() *Cursors { return &v.cursors }

// Standing is what the view is at the moment the delivery asks, read under the view's lock.
func (v *schemaView) Standing() Standing {
	v.mu.Lock()
	defer v.mu.Unlock()
	return Standing{Closed: v.closed, Detached: v.detached.Load(), Unsubscribed: v.unsubscribed, Revision: v.revision}
}

// Detached says that the view was taken out of its upstream. It takes no lock.
func (v *schemaView) Detached() bool { return v.detached.Load() }

// Admitter is the upstream the view reads: the host is asked about the recipient of the answer there.
func (v *schemaView) Admitter() Admitter { return v.upstream }

// sync begins a new delivery: the events that the window was not told are let go, and the next tells the answer whole. It says false for a view that was closed.
func (v *schemaView) sync() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return false
	}
	v.synced, v.opening, v.resetPending = true, true, false
	v.revision++
	return true
}

// reset asks the window to build the view again. A retirement also tells it to discard the old answer.
func (v *schemaView) reset(retired bool) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || !v.synced {
		return false
	}
	v.revision++
	v.resetPending, v.opening = true, true
	v.invalidated = v.invalidated || retired
	return true
}

// finish closes the view, and says whether this call did. A view that a refusal retired is detached, and outlives its retirement in one control only: the refusal.
func (v *schemaView) finish(refused bool) bool {
	// The pause of the reader's panel ends with its view, on every path that closes it.
	v.hidden.Stop()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return false
	}
	v.closed, v.unsubscribed, v.refused = true, !refused, refused
	v.revision++
	v.detached.Store(true)
	return true
}

// notify tells the view that something is owed, and starts the goroutine that tells when none is alive.
func (v *schemaView) notify() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.again = true
	if !v.draining {
		v.draining = true
		go v.drain()
	}
}

// drain tells the window what is owed, one event after another and in order, and ends when nothing is. The goroutine looks at the upstream after it resets what it has been told
// to look again for, so that what is made in between is never lost.
func (v *schemaView) drain() {
	for {
		v.mu.Lock()
		v.again = false
		v.mu.Unlock()
		degraded := v.arm.delivery.Degraded(v.owner)
		// Retirement must not let an old answer acquire the revision of a newer delivery.
		v.upstream.mu.Lock()
		current := v.upstream.answer
		v.mu.Lock()
		v.upstream.mu.Unlock()
		item, ok := v.nextLocked(current, degraded)
		if !ok {
			if v.again {
				v.mu.Unlock()
				continue
			}
			v.draining = false
			v.mu.Unlock()
			return
		}
		v.mu.Unlock()
		v.arm.delivery.Add(item)
	}
}

// nextLocked makes the next event that the window is owed, and says false when it is owed none. The view's lock is held.
func (v *schemaView) nextLocked(current schemaAnswer, degraded bool) (Item, bool) {
	var none Item
	if v.refused && !v.denied {
		v.denied = true
		return v.denialLocked(), true
	}
	if v.closed || v.detached.Load() || !v.synced {
		return none, false
	}
	if v.resetPending {
		v.resetPending = false
		return v.resetLocked(), true
	}
	if v.opening {
		v.generation, v.sequence = uuid.NewString(), 0
		v.toldPayload, v.toldFinding, v.toldDegraded = 0, 0, false
	}
	if v.invalidated {
		v.invalidated = false
		if current.finding.Status != SchemaUnavailable || current.payload != nil {
			var invalid schemaAnswer
			invalid.finding.Status = SchemaUnavailable
			current = invalid
		}
	}
	withAnswer := current.payload != nil && current.payloadVersion != v.toldPayload
	withState := current.findingVersion != v.toldFinding || degraded != v.toldDegraded
	if !v.opening && !withAnswer && !withState {
		return none, false
	}
	state := StateOfSchema(v.upstream.key, current.finding, current.asOf, degraded)
	var event Event
	event.ViewID, event.ViewGeneration, event.Kind, event.State = v.id, v.generation, KindSchema, &state
	size := StateBytes
	if withAnswer {
		event.Schema, size = current.payload, size+len(current.text)
		v.toldPayload = current.payloadVersion
	}
	v.toldFinding, v.toldDegraded, v.opening = current.findingVersion, degraded, false
	v.sequence++
	event.Sequence = strconv.FormatUint(v.sequence, 10)
	return v.itemLocked(event, size, false), true
}

func (v *schemaView) itemLocked(event Event, size int, retained bool) Item {
	var item Item
	item.View, item.Revision, item.Event, item.Bytes = v, v.revision, event, max(size, ControlBytes)
	item.Retained, item.Immediate = retained, true
	return item
}

// resetLocked is the control that tells the window to build the view again. The answer follows it, as a new delivery.
func (v *schemaView) resetLocked() Item {
	var event Event
	event.ViewID, event.ViewGeneration, event.Sequence, event.Kind = v.id, v.generation, "0", KindReset
	event.Reset = &HostSourceViewReset{Reason: resetResync, Message: "The window was not told this view's events, and builds it again."}
	return v.itemLocked(event, ControlBytes, false)
}

// denialLocked is the control that tells the window that the host refuses it. It holds no answer and no coverage, so that it outlives the view's retirement and is told without a
// question of the host.
func (v *schemaView) denialLocked() Item {
	state := StateOfSchema(v.upstream.key, SchemaFinding{Pending: false, Status: "", Code: codeForbidden, Truncation: ""}, time.Time{}, false)
	var event Event
	// A denial retires all outstanding sequences, including an undelivered first event.
	event.ViewID, event.ViewGeneration, event.Sequence, event.Kind, event.State = v.id, v.generation, "0", KindSchema, &state
	return v.itemLocked(event, StateBytes, true)
}
