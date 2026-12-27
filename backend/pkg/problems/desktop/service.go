// Package desktop is the window service of the list of problems: what a window of the host searches and reads, and what
// only a window knows and says to it.
//
// A call is admitted as a window before anything of it is read. A record is served only while what it is of still holds,
// asked when it is served: a connection that is connected, a finding of one that checks read, a window that is open. The
// event [Topic] says only that something changed; no row rides it.
//
// Any page in the window realm can call these, plugin pages included. Agents and browser pages of the audit gateway have
// no way to them.
package desktop

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/query"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Topic is the event that says the list changed. It carries a revision alone.
const Topic = "problems:changes"

// quiet is how long after a change it is told, and so the least time between two events.
const quiet = 100 * time.Millisecond

// The names of the sources of the list that the service tells apart.
const (
	// checksSource is the checks' own name, and findingKey begins the key of one of its findings.
	checksSource = "checks"
	findingKey   = "f:"
	// runsSource is the name of what failed or stalled runs say.
	runsSource = "actions"
	// windowSource begins the name of what a window says.
	windowSource = "window:"
	// reportedByWindow marks a record that a window said, which anything on its page can say.
	reportedByWindow = "reportedByWindow"
)

// The bounds of a request and of what a window publishes.
const (
	maxRequestBytes = 32 << 10
	maxPublishBytes = 2 << 20
	maxWindowRows   = 500
	maxKeyBytes     = 256
	maxLabelBytes   = 256
	maxTitleBytes   = 2 << 10
	maxNameBytes    = 128
	maxIDBytes      = 4 << 10

	codeForbidden = "FORBIDDEN"
	codeNotFound  = "NOT_FOUND"
	codeInvalid   = "INVALID_REQUEST"
	codeLimit     = "RESOURCE_LIMIT"
)

// windowSaid says a source is one whose facts only a window has.
func windowSaid(name string) bool {
	return name == "plugins" || name == "extensions" || name == "activity"
}

// Windows admits the window that makes a call and says when the scope of one has ended. [invocation.AuthenticatedWindows]
// implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
	OnScopeRetire(retired func(invocation.WindowIdentity, *invocation.Scope))
}

// Host is what the service asks about the connections of the checks' records. The check host implements it.
type Host interface {
	Connected(pluginID, connection string) bool
	Serves(pluginID, connection string) bool
}

// waiting is the reason of a row of the checks that says what of a connection is not listed yet.
const waiting = "waiting"

// Read is a connection that the checks read, and whether they have said all they first find of it.
type Read struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Answered   bool   `json:"answered"`
	// Off says that the checks of the connection are turned off.
	Off bool `json:"off,omitempty"`
}

// Config is what the service stands on. Every member is required.
type Config struct {
	Registry *problems.Registry
	Windows  Windows
	Host     Host
	// Checks lists the connections the checks read, in order, and says whether the list may still lack what they first
	// find of one of them.
	Checks func() ([]Read, bool)
	// FollowChecks calls rechecked each time what Checks answers may be another, until the function it answers is
	// called. The list may not have changed with it.
	FollowChecks func(rechecked func()) (stop func())
	// Behind says that the list may lack what the checks of one connection say now. The rechecked of FollowChecks is called once it may no longer.
	Behind func(plugin, connection string) bool
	// Emit tells every window of a change. It does not block.
	Emit func(topic, payload string)
}

// Service is the Wails service of the list. Each exported method is bound to the page.
type Service struct {
	config Config
	// started is when the service was made, with the application.
	started time.Time

	// publishing is held while what the windows say is put together and published, so that it reaches the list in the
	// order it was taken. It guards windows and said.
	publishing sync.Mutex
	// open are the lists that windows have open.
	open lists
	// windows hold what each open window said last, by source and key.
	windows map[*invocation.Scope]map[string]map[string]saying
	said    uint64

	mu sync.Mutex
	// revision is the one to tell, and timer is set while a change waits to be told.
	revision uint64
	timer    *time.Timer
	closed   bool
	leave    func()
	unfollow func()
	// read is what the checks read when windows were last told of it, and owed is set once a window was answered that
	// they had not all answered.
	read []Read
	owed bool
	// behind are the connections that a window was answered the list was behind the checks of.
	behind map[checksOfRequest]bool
}

// saying is one row as a window said it, the latest of which a key shows.
type saying struct {
	record problems.Record
	order  uint64
}

// New returns the service over the ports of config.
func New(config Config) (*Service, error) {
	if config.Registry == nil || config.Windows == nil || config.Host == nil || config.Checks == nil || config.FollowChecks == nil || config.Behind == nil || config.Emit == nil {
		return nil, errors.New("problems: the window service needs the list, windows, the check host and what sends an event")
	}
	s := &Service{ //nolint:exhaustruct // Nothing has been said or told yet.
		config: config, started: time.Now(), windows: map[*invocation.Scope]map[string]map[string]saying{}, behind: map[checksOfRequest]bool{},
	}
	s.leave = config.Registry.Subscribe(s.changed)
	s.unfollow = config.FollowChecks(s.rechecked)
	config.Windows.OnScopeRetire(s.retired)
	return s, nil
}

// ServiceShutdown stops the events.
func (s *Service) ServiceShutdown() error {
	s.leave()
	s.unfollow()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	return nil
}

func (s *Service) changed(revision uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.revision = revision
	if s.timer == nil {
		s.timer = time.AfterFunc(quiet, s.tell)
	}
}

// rechecked tells the windows when the checks read another set of connections, have answered for those a window was
// told they had not, or the list has caught up with the checks of one that a window was told it was behind.
func (s *Service) rechecked() {
	s.mu.Lock()
	read, checking := s.config.Checks()
	told := !checking && s.owed || !slices.Equal(read, s.read)
	s.read, s.owed = read, checking
	for of := range s.behind {
		if !s.config.Behind(of.Plugin, of.Connection) {
			delete(s.behind, of)
			told = true
		}
	}
	revision := s.revision
	s.mu.Unlock()
	if told {
		s.changed(revision)
	}
}

// checks is what the checks read now, for an answer. A window that hears that they are not done is owed the news.
func (s *Service) checks() ([]Read, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	read, checking := s.config.Checks()
	s.owed = s.owed || checking
	return read, checking
}

// lags says whether the list is behind the checks of the connection that a search is narrowed to. A window that hears so is owed the news.
func (s *Service) lags(of *checksOfRequest) bool {
	if of == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.config.Behind(of.Plugin, of.Connection) {
		return false
	}
	s.behind[*of] = true
	return true
}

func (s *Service) tell() {
	s.mu.Lock()
	revision, closed := s.revision, s.closed
	s.timer = nil
	s.mu.Unlock()
	if !closed {
		s.config.Emit(Topic, fmt.Sprintf(`{"revision":%d}`, revision))
	}
}

// retired drops what a window that is gone had said.
func (s *Service) retired(_ invocation.WindowIdentity, scope *invocation.Scope) {
	s.publishing.Lock()
	defer s.publishing.Unlock()
	s.drop(scope)
	s.open.drop(scope)
}

// drop takes a window out: what only it said leaves at once. publishing is held.
func (s *Service) drop(scope *invocation.Scope) {
	gone := s.windows[scope]
	delete(s.windows, scope)
	for name := range gone {
		source := sourceOf(name)
		records, saidStill := s.together(name)
		var keys []string
		for _, key := range s.config.Registry.Keys(source) {
			if !saidStill[key] {
				keys = append(keys, key)
			}
		}
		s.config.Registry.Publish(source, records, keys)
	}
}

// together is what the open windows say of one source, one row for each key: the latest said. publishing is held.
func (s *Service) together(name string) ([]problems.Record, map[string]bool) {
	latest := map[string]saying{}
	for _, sources := range s.windows {
		for key, one := range sources[name] {
			if held, ok := latest[key]; !ok || held.order < one.order {
				latest[key] = one
			}
		}
	}
	records := make([]problems.Record, 0, len(latest))
	keys := make(map[string]bool, len(latest))
	for key, one := range latest {
		records = append(records, one.record)
		keys[key] = true
	}
	return records, keys
}

// sourceOf is the source in the list of what the windows say under a name: of no window, so that two windows that say
// one thing are one problem, and its snooze outlives both.
func sourceOf(name string) problems.Source {
	return problems.Source{Name: windowSource + name, Plugin: "", Connection: "", Window: ""}
}

// request is one decoded request, which says whether it is within its bounds.
type request interface{ check() error }

func refusal(code, sentence string) error {
	out := apperror.ForResource(resourcev2.NewError(code, ""), "")
	out.Detail = sentence
	return out
}

func errInvalid() error  { return refusal(codeInvalid, "The request is not valid.") }
func errTooLarge() error { return refusal(codeLimit, "The request is too large.") }
func errNotFound() error { return refusal(codeNotFound, "The problem was not found.") }

// Admit refuses a call that no window made or that is larger than a request is, and then reads it strictly.
func Admit(ctx context.Context, windows Windows, encoded string, out any) (*invocation.Scope, error) {
	return admitted(ctx, windows, encoded, maxRequestBytes, out)
}

// Refused is what a request that is not valid is answered with.
func Refused() error { return errInvalid() }

func admitted(ctx context.Context, windows Windows, encoded string, limit int, out any) (*invocation.Scope, error) {
	_, scope, err := windows.AdmitCaller(ctx)
	if err != nil {
		return nil, refusal(codeForbidden, "The call is not allowed.")
	}
	if len(encoded) > limit {
		return nil, errTooLarge()
	}
	if err = transportjson.Decode(encoded, out); err != nil {
		return nil, errInvalid()
	}
	return scope, nil
}

// admit is [Admit] with the limit of the call, and the check of the request.
func (s *Service) admit(ctx context.Context, encoded string, limit int, out request) (*invocation.Scope, error) {
	scope, err := admitted(ctx, s.config.Windows, encoded, limit, out)
	if err != nil {
		return nil, err
	}
	return scope, out.check()
}

// AccessOf says what is served at the moment it is asked, asking the host once of each connection.
func AccessOf(host Host) query.Access {
	type of struct{ plugin, connection string }
	connected, serves := map[of]bool{}, map[of]bool{}
	ask := func(held map[of]bool, one of, holds func(string, string) bool) bool {
		answer, known := held[one]
		if !known {
			answer = holds(one.plugin, one.connection)
			held[one] = answer
		}
		return answer
	}
	source := func(src problems.Source) bool {
		return src.Name != checksSource || src.Plugin == "" || ask(connected, of{src.Plugin, src.Connection}, host.Connected)
	}
	return query.Access{
		Source: source,
		Record: func(r *problems.Record) bool {
			// What is not listed yet is not something that could not be checked: a search says so by Checking, until the
			// type has answered or failed.
			if !source(r.Source) || r.Source.Name == checksSource && r.Reason == waiting {
				return false
			}
			// A finding of a connection that checks no longer read is not served, however late the list is told.
			return r.Source.Name != checksSource || !strings.HasPrefix(r.Key, findingKey) ||
				ask(serves, of{r.Source.Plugin, r.Source.Connection}, host.Serves)
		},
	}
}

// Subject is what a row is about, and where it goes.
type Subject struct {
	Kind       string                        `json:"kind,omitempty"`
	Plugin     string                        `json:"plugin,omitempty"`
	Connection string                        `json:"connection,omitempty"`
	Page       string                        `json:"page,omitempty"`
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	AddressKey string                        `json:"addressKey,omitempty"`
	Part       *resourcev2.Part              `json:"part,omitempty"`
}

// Row is one problem. Every text of it is drawn as text.
type Row struct {
	ID             string            `json:"id"`
	Source         string            `json:"source"`
	Key            string            `json:"key"`
	Subject        Subject           `json:"subject"`
	Severity       string            `json:"severity"`
	Category       string            `json:"category,omitempty"`
	Class          string            `json:"class,omitempty"`
	Label          string            `json:"label,omitempty"`
	Title          string            `json:"title"`
	SourceName     string            `json:"sourceName,omitempty"`
	TargetName     string            `json:"targetName,omitempty"`
	ConnectionName string            `json:"connectionName,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	FirstSeen      time.Time         `json:"firstSeen"`
	LastSeen       time.Time         `json:"lastSeen"`
	Count          int               `json:"count"`
	State          string            `json:"state"`
	Stale          bool              `json:"stale,omitempty"`
	Unknown        bool              `json:"unknown,omitempty"`
	Flapping       bool              `json:"flapping,omitempty"`
	Fixable        bool              `json:"fixable,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	// Members is how many problems a row of a folded search stands for, where that is more than one. Group is what its
	// members are asked for by, and TypeName what one of them is.
	Members  int    `json:"members,omitempty"`
	Group    string `json:"group,omitempty"`
	TypeName string `json:"typeName,omitempty"`
	// Cause is what the row's problems have for a cause. Under is how many problems are under a row that is a cause,
	// which Group asks for, and Thing is set for a cause that is no problem of its own: there is nothing to get of it.
	Cause *RowCause `json:"cause,omitempty"`
	Under int       `json:"under,omitempty"`
	Thing *RowThing `json:"thing,omitempty"`
	// UnderWorst is the worst severity under a cause, where that is worse than the cause's own.
	UnderWorst string `json:"underWorst,omitempty"`
	// SnoozedUntil is when a snoozed row shows again, absent for one that does when what it says changes.
	SnoozedUntil time.Time `json:"snoozedUntil,omitzero"`
}

// RowCause is the cause that a row names. Every text of it is drawn as text.
type RowCause struct {
	// ID is that of the cause's problem, and is empty for a cause that is none.
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Label string `json:"label,omitempty"`
	// Probable is of a cause that is not sure, under which nothing is counted.
	Probable bool `json:"probable,omitempty"`
	// Part says the row is part of it, its owner, and not because of it.
	Part bool `json:"part,omitempty"`
	// Reason says why the link holds, as whoever declared it worded it.
	Reason string `json:"reason,omitempty"`
	// State is that of a cause that is no problem: the word of the host for what it is in.
	State string `json:"state,omitempty"`
}

// RowThing is what a cause that is no problem is: its type, and a word of the host for what it is in.
type RowThing struct {
	TypeName string `json:"typeName,omitempty"`
	State    string `json:"state,omitempty"`
}

// NotRead counts the problems whose causes could not be read, for one reason.
type NotRead struct {
	Reason   string `json:"reason"`
	Problems int    `json:"problems"`
}

func causeOf(cause *problems.Cause) *RowCause {
	out := &RowCause{ID: "", Name: cause.Head.TargetName, Label: cause.Head.Label, Probable: cause.Weak, Part: cause.Part, Reason: cause.Reason, State: ""}
	if cause.Thing == nil {
		out.ID = idOf(cause.Head)
	} else {
		out.State = cause.Thing.State
	}
	if out.Name == "" {
		out.Name = cause.Head.Title
	}
	return out
}

// linkedRows are records of one snapshot as rows, with what causes each and what is under it.
func linkedRows(snapshot problems.Snapshot, access query.Access, records []*problems.Record) []Row {
	rows := rowsOf(records)
	causes := problems.CausesOf(snapshot, access.Record)
	arranged := problems.Arrange(snapshot, access.Record, 0)
	for i, record := range records {
		if cause, ok := causes.Of(record); ok {
			rows[i].Cause = causeOf(&cause)
		}
		if group := arranged.Heading(record); group != nil {
			rows[i].Under, rows[i].Group = len(group.Members), group.ID
			for _, member := range group.Members {
				if member.Severity.Rank() > max(record.Severity.Rank(), severity.Severity(rows[i].UnderWorst).Rank()) {
					rows[i].UnderWorst = string(member.Severity)
				}
			}
		}
	}
	return rows
}

// untils says of each snoozed row until when it is hidden, and of one that stands for no other how many problems its
// snooze hides with it: they are under it no more.
func (s *Service) untils(rows []Row) {
	for i := range rows {
		if row := &rows[i]; row.State == string(problems.StateSnoozed) && row.Members == 0 {
			if source, key, ok := parseID(row.ID); ok {
				row.SnoozedUntil, _ = s.config.Registry.SnoozeOf(source, key)
				if row.Under == 0 {
					row.Under = s.config.Registry.MutedWith(source, key)
				}
			}
		}
	}
}

// idOf names one record to a window: its source and key.
func idOf(r *problems.Record) string {
	// Texts alone, which always encode.
	encoded, _ := json.Marshal([]string{r.Source.Name, r.Source.Plugin, r.Source.Connection, r.Source.Window, r.Key})
	return base64.RawURLEncoding.EncodeToString(encoded)
}

// RowOf is a record as a row.
func RowOf(r *problems.Record) Row { return rowOf(r) }

func rowOf(r *problems.Record) Row {
	s := &r.Subject
	return Row{
		ID: idOf(r), Source: r.Source.Name, Key: r.Key,
		Subject: Subject{
			Kind: string(s.Kind), Plugin: s.Plugin, Connection: s.Connection, Page: s.Page, Reference: s.Reference,
			AddressKey: s.AddressKey, Part: s.Part,
		},
		Severity: string(r.Severity), Category: r.Category, Class: r.Class, Label: r.Label, Title: r.Title,
		SourceName: r.SourceName, TargetName: r.TargetName, ConnectionName: r.ConnectionName, Labels: r.Labels,
		FirstSeen: r.FirstSeen, LastSeen: r.LastSeen, Count: r.Count, State: string(r.State), Stale: r.Stale,
		Unknown: r.Unknown, Flapping: r.Flapping, Fixable: r.Fixable, Reason: r.Reason,
	}
}

func rowsOf(records []*problems.Record) []Row {
	rows := make([]Row, len(records))
	for i, r := range records {
		rows[i] = rowOf(r)
	}
	return rows
}

type searchRequest struct {
	Query  string `json:"query"`
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
	// Fold makes one row of what one check says of the things of one owner; Group asks for the members of one, or for
	// the problems under a cause.
	Fold  bool   `json:"fold"`
	Group string `json:"group"`
	// AsOf is the revision of the answer that the list on screen is of: what was a row of it stays one. Zero is the list
	// now.
	AsOf uint64 `json:"asOf"`
	// Causes counts the problems under a cause with it: a window that draws what is under one asks for this.
	Causes bool `json:"causes"`
	// Scope and ChecksOf narrow to 1 to 64 values of one dimension and to what a plugin's own checks found on a connection: what a query's text cannot carry.
	Scope    *scopeRequest    `json:"scope"`
	ChecksOf *checksOfRequest `json:"checksOf"`
}

type checksOfRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

type scopeRequest struct {
	Dimension string   `json:"dimension"`
	Values    []string `json:"values"`
}

// narrow applies what the request says beside its query.
func (r *searchRequest) narrow(q *query.Query) error {
	if r.ChecksOf != nil {
		q.ChecksOf(r.ChecksOf.Plugin, r.ChecksOf.Connection)
	}
	if r.Scope == nil {
		return nil
	}
	return q.Within(r.Scope.Dimension, r.Scope.Values)
}

func (r *searchRequest) check() error {
	if r.Limit < 0 || len(r.Group) > maxNameBytes {
		return errInvalid()
	}
	return nil
}

// Count is how many matching problems have one value.
type Count struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Facets count the evaluated matches by what a person narrows by: what a narrowed search lists.
type Facets struct {
	Severity   []Count `json:"severity"`
	Category   []Count `json:"category"`
	Connection []Count `json:"connection"`
	Class      []Count `json:"class"`
	Scope      []Count `json:"scope"`
}

// SearchAnswer is one page of a search.
type SearchAnswer struct {
	Rows []Row `json:"rows"`
	// Cursor asks for the next page, and is empty on the last.
	Cursor string `json:"cursor"`
	Facets Facets `json:"facets"`
	Total  int    `json:"total"`
	// Unsure counts the ones of Total that are stale or unknown, which are listed after all the others.
	Unsure int `json:"unsure"`
	// PutAway counts the ones of Total that somebody snoozed or suppressed, the unsure ones left out.
	PutAway int `json:"putAway"`
	// Open counts the open problems of the whole list, whatever was asked for: what the tool's tab says.
	Open int `json:"open"`
	// OpenUnder counts those of the whole list that are under a cause, which Open does not.
	OpenUnder int `json:"openUnder,omitempty"`
	// Worst is the worst severity of the open ones, and is empty when there is none.
	Worst string `json:"worst"`
	// Notes counts the rows that a search of the notes lists, the stale ones among them.
	Notes    int    `json:"notes"`
	LeftOut  int    `json:"leftOut"`
	Revision uint64 `json:"revision"`
	// Reads are the connections the checks read, and Checking says the list may lack what they first find of one.
	Reads    []Read `json:"reads"`
	Checking bool   `json:"checking"`
	// Resolved says that something resolved that is served now: there is something to ask for.
	Resolved bool `json:"resolved,omitempty"`
	// Unread says that a connection was not read for a time: Problems says that beside what resolved, Home does not.
	Unread bool `json:"unread,omitempty"`
	// Lost is when the oldest loss began that lasts now, and is empty while everything is read that nobody switched
	// off.
	Lost string `json:"lost,omitempty"`
	// LostConnections are the connections that are lost now, and whose loss the number of open problems says nothing of.
	LostConnections []LostConnection `json:"lostConnections,omitempty"`
	// UnderTotal counts the matching problems that are under a cause, which Total does not.
	UnderTotal int `json:"underTotal,omitempty"`
	// CausesNotRead counts, by the reason, the problems of which it is not known whether they have a cause.
	CausesNotRead []NotRead `json:"causesNotRead,omitempty"`
	// Behind says, of a search narrowed by ChecksOf, that the list may lack what the checks of that connection say now.
	Behind bool `json:"behind,omitempty"`
}

func notRead(unread map[string]int) []NotRead {
	out := make([]NotRead, 0, len(unread))
	for _, reason := range slices.Sorted(maps.Keys(unread)) {
		out = append(out, NotRead{Reason: reason, Problems: unread[reason]})
	}
	return out
}

func counts(of []query.Count) []Count {
	out := make([]Count, len(of))
	for i, one := range of {
		out[i] = Count(one)
	}
	return out
}

// Search answers one page of the problems that the query asks for.
func (s *Service) Search(ctx context.Context, encoded string) (*SearchAnswer, error) {
	var in searchRequest
	scope, err := s.admit(ctx, encoded, maxRequestBytes, &in)
	if err != nil {
		return nil, err
	}
	asked, err := query.Parse(in.Query, time.Now(), time.Local)
	if err != nil {
		// The errors of a query are of the host's words and name a key of the host.
		return nil, refusal(codeInvalid, err.Error())
	}
	// The problems under a cause are folded by owner as the list is; the members of one owner are listed one by one.
	asked.Fold, asked.Group, asked.AsOf = in.Fold && (in.Group == "" || problems.IsGroup(in.Group)), in.Group, in.AsOf
	// What is under a cause is asked for only by who draws causes.
	asked.Causes = in.Causes || problems.IsGroup(in.Group)
	if asked.Causes {
		asked.Shown = s.open.of(scope, &in)
	}
	if err = in.narrow(&asked); err != nil {
		return nil, errInvalid()
	}
	// Before the list is read: a list read first could lack rows that the checks have published by the time they say so.
	reads, checking := s.checks()
	// After the reads: a connection that has answered has said what it found, which waits for a rebuild while the list does not hold it.
	behind := s.lags(in.ChecksOf)
	snapshot, access := s.config.Registry.Snapshot(), AccessOf(s.config.Host)
	found, err := query.Search(snapshot, access, asked, in.Cursor, in.Limit)
	if err != nil {
		return nil, errInvalid()
	}
	rows := rowsOf(found.Rows)
	for i, fold := range found.Folds {
		if fold.Count > 1 {
			first := found.Rows[i]
			rows[i].Members, rows[i].Group, rows[i].TypeName, rows[i].State = fold.Count, cmp.Or(fold.Group, first.Group), first.TypeNames[0], string(fold.State)
		}
		if fold.Cause != nil {
			rows[i].Cause = causeOf(fold.Cause)
		}
		if fold.Under > 0 {
			rows[i].Under, rows[i].Group, rows[i].UnderWorst = fold.Under, fold.Group, string(fold.Worst)
		}
		if thing := fold.Thing; thing != nil {
			// No id of a problem holds a colon.
			rows[i].ID, rows[i].Thing = fold.Group, &RowThing{TypeName: thing.TypeName, State: thing.State}
		}
	}
	s.untils(rows)
	lost, lostConnections := lostOf(s.config.Registry)
	return &SearchAnswer{
		UnderTotal: found.UnderTotal, CausesNotRead: notRead(snapshot.Unread(access.Source)), Behind: behind,
		Rows: rows, Cursor: found.Cursor, Total: found.Total, Unsure: found.Unsure, PutAway: found.PutAway, Open: found.Open, OpenUnder: found.OpenUnder, Worst: string(found.Worst),
		Notes:    found.Notes,
		LeftOut:  found.LeftOut,
		Revision: found.Revision,
		Reads:    reads,
		Checking: checking,
		Resolved: s.config.Registry.HasResolved(s.started, AccessOf(s.config.Host).Record),
		Unread:   s.config.Registry.HasGaps(s.started),
		Lost:     lost, LostConnections: lostConnections,
		Facets: Facets{
			Severity: counts(found.Facets.Severity), Category: counts(found.Facets.Category),
			Connection: counts(found.Facets.Connection), Class: counts(found.Facets.Class), Scope: counts(found.Facets.Scope),
		},
	}, nil
}

// LostConnection is a connection that is lost.
type LostConnection struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
}

// lostOf words [problems.Registry.Lost], "" and none where nothing is lost.
func lostOf(registry *problems.Registry) (string, []LostConnection) {
	lost, since := registry.Lost()
	if len(lost) == 0 {
		return "", nil
	}
	out := make([]LostConnection, len(lost))
	for i, one := range lost {
		out[i] = LostConnection{Plugin: one.Plugin, Connection: one.ID}
	}
	return since.UTC().Format(time.RFC3339Nano), out
}

type getRequest struct {
	ID string `json:"id"`
}

func (r *getRequest) check() error {
	if len(r.ID) > maxIDBytes {
		return errTooLarge()
	}
	if r.ID == "" {
		return errInvalid()
	}
	return nil
}

// Get answers one problem.
func (s *Service) Get(ctx context.Context, encoded string) (*Row, error) {
	var in getRequest
	if _, err := s.admit(ctx, encoded, maxRequestBytes, &in); err != nil {
		return nil, err
	}
	access, snapshot := AccessOf(s.config.Host), s.config.Registry.Snapshot()
	if r := findIn(snapshot, in.ID); r != nil && access.Record(r) {
		rows := linkedRows(snapshot, access, []*problems.Record{r})
		s.untils(rows)
		return &rows[0], nil
	}
	return nil, errNotFound()
}

// find is the record of an id, or nil.
func find(registry *problems.Registry, id string) *problems.Record {
	return findIn(registry.Snapshot(), id)
}

func findIn(snapshot problems.Snapshot, id string) *problems.Record {
	for _, r := range snapshot.Records {
		if idOf(r) == id {
			return r
		}
	}
	return nil
}

type subjectRequest struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	AddressKey string `json:"addressKey"`
}

func (r *subjectRequest) check() error {
	if len(r.Plugin) > maxNameBytes || len(r.Connection) > ident.MaxConnectionIDBytes || len(r.AddressKey) > maxIDBytes {
		return errTooLarge()
	}
	if r.Plugin == "" || r.Connection == "" || r.AddressKey == "" {
		return errInvalid()
	}
	return nil
}

// SubjectAnswer is what is wrong with one resource.
type SubjectAnswer struct {
	Rows []Row `json:"rows"`
}

// ForSubject answers the problems of one resource on one connection.
func (s *Service) ForSubject(ctx context.Context, encoded string) (*SubjectAnswer, error) {
	var in subjectRequest
	if _, err := s.admit(ctx, encoded, maxRequestBytes, &in); err != nil {
		return nil, err
	}
	access, snapshot := AccessOf(s.config.Host), s.config.Registry.Snapshot()
	var records []*problems.Record
	for _, r := range snapshot.ForSubject(in.Plugin, in.Connection, in.AddressKey) {
		if access.Record(r) {
			records = append(records, r)
		}
	}
	rows := linkedRows(snapshot, access, records)
	s.untils(rows)
	return &SubjectAnswer{Rows: rows}, nil
}

type publishedSubject struct {
	Kind       problems.SubjectKind `json:"kind"`
	Plugin     string               `json:"plugin"`
	Connection string               `json:"connection"`
	Page       string               `json:"page"`
}

type publishedRow struct {
	Key        string            `json:"key"`
	Severity   severity.Severity `json:"severity"`
	Category   string            `json:"category"`
	Label      string            `json:"label"`
	Title      string            `json:"title"`
	SourceName string            `json:"sourceName"`
	TargetName string            `json:"targetName"`
	Subject    publishedSubject  `json:"subject"`
}

type publishRequest struct {
	Source string         `json:"source"`
	Rows   []publishedRow `json:"rows"`
	// Gone are the keys that ended on purpose, which do not cool down.
	Gone []string `json:"gone"`
}

func (r *publishRequest) check() error {
	if len(r.Rows) > maxWindowRows || len(r.Gone) > maxWindowRows {
		return errTooLarge()
	}
	if !windowSaid(r.Source) {
		return errInvalid()
	}
	for i := range r.Rows {
		row := &r.Rows[i]
		subject := &row.Subject
		if len(row.Key) > maxKeyBytes || len(row.Label) > maxLabelBytes || len(row.Title) > maxTitleBytes ||
			len(row.Category) > maxNameBytes || len(row.SourceName) > maxNameBytes || len(row.TargetName) > maxNameBytes ||
			len(subject.Plugin) > maxNameBytes || len(subject.Connection) > ident.MaxConnectionIDBytes || len(subject.Page) > maxKeyBytes {
			return errTooLarge()
		}
		// A window speaks of no resource: a row of one is the host's to say.
		switch subject.Kind {
		case problems.SubjectNone, problems.SubjectPlugin, problems.SubjectConnection, problems.SubjectPage:
		case problems.SubjectResource:
			return errInvalid()
		default:
			return errInvalid()
		}
		if row.Key == "" || !row.Severity.Valid() {
			return errInvalid()
		}
	}
	for _, key := range r.Gone {
		if len(key) > maxKeyBytes {
			return errTooLarge()
		}
	}
	return nil
}

// clean is a text of a page as a row draws it: one line.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, text)
}

// PublishAnswer says a publication was taken.
type PublishAnswer struct {
	Rows int `json:"rows"`
}

// Publish replaces what one window says of one of its sources.
func (s *Service) Publish(ctx context.Context, encoded string) (*PublishAnswer, error) {
	var in publishRequest
	scope, err := s.admit(ctx, encoded, maxPublishBytes, &in)
	if err != nil {
		return nil, err
	}
	s.publishing.Lock()
	defer s.publishing.Unlock()
	sayings := make(map[string]saying, len(in.Rows))
	for i := range in.Rows {
		row := &in.Rows[i]
		s.said++
		sayings[row.Key] = saying{order: s.said, record: problems.Record{ //nolint:exhaustruct // A window says nothing of a resource or of evidence.
			Key: row.Key,
			Subject: problems.Subject{ //nolint:exhaustruct // Not of a resource.
				Kind: row.Subject.Kind, Plugin: clean(row.Subject.Plugin), Connection: clean(row.Subject.Connection),
				Page: clean(row.Subject.Page),
			},
			Severity: row.Severity, Category: clean(row.Category), Label: clean(row.Label), Title: clean(row.Title),
			SourceName: clean(row.SourceName), TargetName: clean(row.TargetName), Reason: reportedByWindow,
		}}
	}
	held := s.windows[scope]
	if held == nil {
		held = map[string]map[string]saying{}
		s.windows[scope] = held
	}
	held[in.Source] = sayings
	// What one window says ended does not end while another says it: the list keeps what is among the records.
	records, _ := s.together(in.Source)
	s.config.Registry.Publish(sourceOf(in.Source), records, in.Gone)
	// A window whose scope ended while this ran is told of no more: what it said leaves now.
	if _, now, again := s.config.Windows.AdmitCaller(ctx); again != nil || now != scope {
		s.drop(scope)
		return nil, refusal(codeForbidden, "The call is not allowed.")
	}
	return &PublishAnswer{Rows: len(sayings)}, nil
}
