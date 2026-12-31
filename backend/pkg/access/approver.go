package access

import (
	"cmp"
	"context"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Origin identifies the finding behind a fix or rollback. Only a rollback names an earlier run.
// The host supplies the origin independently of both the caller's identity and the action input.
type Origin struct {
	Kind         string `json:"kind"`
	CheckID      string `json:"checkID"`
	CheckVersion string `json:"checkVersion"`
	FindingID    string `json:"findingID"`
	FixID        string `json:"fixID"`
	EvidenceHash string `json:"evidenceHash,omitempty"`
	OfRun        string `json:"ofRun,omitempty"`
}

// Validate applies the journal's bounds before a run is admitted.
func (o Origin) Validate() error {
	return graphhistory.ActionOrigin(o).Validate()
}

// Subject names the admitted target for display. Only Target carries authority.
type Subject struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Meta string `json:"meta"`
	// Scope is where the target is, where the confirmation's target does not say it, by the dimensions of its type. ScopeUnknown says it
	// has one that the host could not carry.
	Scope        []SubjectScope `json:"scope,omitempty"`
	ScopeUnknown bool           `json:"scopeUnknown,omitempty"`
}

// TitlePart is a part of the title of a question: words, or a value, which is data and is drawn as an element of its own. Name is the
// parameter of the action that the value is of, empty for the target.
type TitlePart struct {
	Text  string `json:"text"`
	Value bool   `json:"value,omitempty"`
	Name  string `json:"name,omitempty"`
}

// Fact is one row of a question of the host's, drawn under its title as the target of an action is: a label that is the host's own, and values, which may be texts of
// anyone's. A value is drawn as a value, so that none passes for a row.
type Fact struct {
	Label  string      `json:"label"`
	Values []FactValue `json:"values"`
}

// ConnectionRef names a connection to the host: the plugin whose connection it is, and its id. No connection is the zero value.
type ConnectionRef struct{ Plugin, Connection string }

// ConnectionTile is how every window draws a connection. A person approves by it, so it is the host's own record of the connection: the
// host's window sets it as it shows a question, from a [ConnectionRef], over whatever a question brings. No caller says it, and there is
// none where a plugin's pack changes how the connection is drawn. A plugin has one say in it: the color it offered for a connection of its
// own, where the person chose none.
type ConnectionTile struct {
	Letters string `json:"letters"`
	Icon    string `json:"icon,omitempty"`
	// Src is a picture as a data URL, and Mask says that it is a glyph.
	Src  string `json:"src,omitempty"`
	Mask bool   `json:"mask,omitempty"`
	Tone string `json:"tone,omitempty"`
}

// ConnectionEnvironment is the word of a connection for its environment, as every window says it beside its name. The host's window sets it
// as it shows a question, as it does the [ConnectionTile], and no caller says it. None: nobody said a word of the connection.
type ConnectionEnvironment struct {
	Word string `json:"word"`
	// Whole is all of the word, where Word is cut.
	Whole string `json:"whole,omitempty"`
	// Production says whether the word counts as production, and is absent where nobody said so.
	Production *bool `json:"production,omitempty"`
	// Doubt says why the word may not hold now: "replaced", "unconfirmed" or "unread".
	Doubt string `json:"doubt,omitempty"`
}

// Said is the environment in words, for the system's own dialog, and empty where the word is certainly harmless: the rule and the words of
// every window (ui-next/shell/doubt.ts).
func (e *ConnectionEnvironment) Said() string {
	if e == nil || e.Doubt == "" && e.Production != nil && !*e.Production {
		return ""
	}
	word := cmp.Or(e.Whole, e.Word)
	switch {
	case e.Doubt == "":
		return word
	case e.Word == NotKnownHere:
		return e.Word
	case e.Doubt == DoubtUnread:
		return word + "? Cannot be read now"
	}
	return word + "? May be another system now"
}

const (
	// NotKnownHere is the word where nobody can read whether there is one, or that has none here.
	NotKnownHere = "Not known here"
	// DoubtUnread says of a word that it cannot be read now.
	DoubtUnread = "unread"
)

// FactValue is one value of a [Fact].
type FactValue struct {
	Text string `json:"text"`
	// Was is what Text replaces; the window draws the two with its own arrow between them.
	Was string `json:"was,omitempty"`
	// Note stands beside it, muted: a type, an id, the setting it is of. Help only explains, behind a glyph. Warn is a mark that a person must see.
	Note string `json:"note,omitempty"`
	Help string `json:"help,omitempty"`
	Warn string `json:"warn,omitempty"`
	// Address is an address, which is shown whole.
	Address bool `json:"address,omitempty"`
	// Connection is the connection that Text names, Tile its tile and Environment the word of its environment.
	Connection  ConnectionRef          `json:"-"`
	Tile        *ConnectionTile        `json:"tile,omitempty"`
	Environment *ConnectionEnvironment `json:"environment,omitempty"`
}

// TypeTarget names the resource type of an action on a type, for display. IDDimension is the dimension of its scope that selects objects by their id, if one does.
type TypeTarget struct {
	Name string `json:"name"`
	// ID is the type's id, set where another type of the connection is shown under the same name.
	ID          string `json:"id,omitempty"`
	IDDimension string `json:"idDimension,omitempty"`
}

// SubjectScope is one part of a target's scope. The dimension is the label that the plugin's contract gives it.
type SubjectScope struct {
	Dimension string `json:"dimension"`
	Value     string `json:"value"`
}

// EvidenceRow is one observation behind a finding, not an action argument.
type EvidenceRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Change is a redacted change shown to the approver. Values are JSON text.
type Change struct {
	Path string `json:"path"`
	// Name is the host's reading of Path as a person says it, for the lines of a plan.
	Name   string `json:"name,omitempty"`
	Op     string `json:"op"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// The sources of a Note: the host's own words, which the consent window says as its own, and a check pack's, which it quotes.
const (
	NoteFromHost  = "host"
	NoteFromCheck = "check"
)

// Note is one thing more that the person is told of a fix or a rollback.
type Note struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// Suggester is a plugin that suggests a run, as the question names it.
type Suggester struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// RunContext explains a fix or rollback. The host supplies the finding. Only
// the hub supplies the changes, omitted count and time of its own preview.
// A nil PreviewedAt means no preview, not a preview with no changes.
type RunContext struct {
	CheckID        string        `json:"checkID"`
	CheckTitle     string        `json:"checkTitle,omitempty"`
	Message        string        `json:"message,omitempty"`
	Evidence       []EvidenceRow `json:"evidence,omitempty"`
	Verification   string        `json:"verification,omitempty"`
	Changes        []Change      `json:"changes,omitempty"`
	OmittedChanges int           `json:"omittedChanges,omitempty"`
	PreviewedAt    *time.Time    `json:"previewedAt,omitempty"`
	// Unchecked says the host computed the changes itself, from the stored object and an edited copy, with no answer from the plugin's server.
	// It is set only with PreviewedAt, and absent from every other question.
	Unchecked bool `json:"unchecked,omitempty"`
	// ServerChanges is where what the plugin's dry run would store differs from the edit: Before is what was asked for and After what the server would
	// store. It is set only for a checked apply. OmittedServerChanges counts the differences that are not listed.
	ServerChanges        []Change `json:"serverChanges,omitempty"`
	OmittedServerChanges int      `json:"omittedServerChanges,omitempty"`
	// SuggestedBy is the plugin whose check suggests a fix that runs another plugin's action, on a type that is lent to it.
	SuggestedBy *Suggester `json:"suggestedBy,omitempty"`
	// Notes is what else the person is told of a fix or a rollback.
	Notes []Note `json:"notes,omitempty"`
	// Warnings is what the dry run of a fix said beside its changes: the plugin's text and the host's notices of what it left out.
	Warnings []string `json:"warnings,omitempty"`
}

// DependentsNotCounted is the reason of a count the graph did not give. It is the one reason, whatever kept the graph from answering: no history, an index that is not ready, a connection the
// person may not read or a read that ran out of time. A person is told that the graph gave no count and is never told which of these it was.
const DependentsNotCounted = "notCounted"

// MaxDependentTypes is how many resource types a [DependentCounts] lists. A target that has dependents of more types says how many are left out.
const MaxDependentTypes = 16

// DependentNumber is a number the graph counted. N is exact unless AtLeast is set: then a bound stopped the count, and there are N or more.
type DependentNumber struct {
	N       int  `json:"n"`
	AtLeast bool `json:"atLeast,omitempty"`
}

// DependentCount is how many resources of one resource type depend on the target. The type is a name that the plugin of the target chose: it is drawn as data and never as the host's words.
type DependentCount struct {
	Type string `json:"type"`
	DependentNumber
}

// DependentCounts is what the graph counted of the resources that depend on the target of a destructive action, as the person who is asked can read them. It counts, and never names a resource.
// Exactly one of Total and Reason is set. A zero Total with no Partial is a count of none; a zero Total that is Partial is not a claim that nothing depends on the target.
type DependentCounts struct {
	// Total is every dependent the graph counted, and is absent when it gave no count.
	Total *DependentNumber `json:"total,omitempty"`
	// ByType partitions Total by resource type, at most [MaxDependentTypes] of them, in order of type.
	ByType []DependentCount `json:"byType,omitempty"`
	// OmittedTypes is how many types ByType leaves out.
	OmittedTypes int `json:"omittedTypes,omitempty"`
	// Partial says that the graph did not read everything that could depend on the target: a population was not observed, or a bound cut the read.
	Partial bool `json:"partial,omitempty"`
	// Reason is [DependentsNotCounted] when the graph gave no count.
	Reason string `json:"reason,omitempty"`
	// EveryType is not part of a question. Where ByType leaves types out, it holds all of them, for the host to compare two counts by.
	EveryType []DependentCount `json:"-"`
}

// NotCounted is the answer of a graph that gave no count.
func NotCounted() DependentCounts {
	return DependentCounts{Total: nil, ByType: nil, OmittedTypes: 0, Partial: false, Reason: DependentsNotCounted}
}

// Consistent says whether the counts can be true of one target. The consent window refuses a question that holds counts that cannot, so the host must never send one: a count has a total or the
// reason there is none and not both; no type is listed twice, and none with no count; the types of an exact total never add up to more than it, and what it has over them is at least one for each type
// that is left out; no type is bounded under a total that is exact; and nothing is left out of a list that is not there to say it.
func (c DependentCounts) Consistent() bool {
	if c.Total == nil {
		return c.Reason == DependentsNotCounted && len(c.ByType) == 0 && c.OmittedTypes == 0 && !c.Partial
	}
	if c.Reason != "" || c.Total.N < 0 || c.OmittedTypes < 0 || len(c.ByType) > MaxDependentTypes {
		return false
	}
	seen := make(map[string]struct{}, len(c.ByType))
	sum := 0
	for _, one := range c.ByType {
		if _, twice := seen[one.Type]; twice || one.Type == "" || one.N <= 0 || (one.AtLeast && !c.Total.AtLeast) {
			return false
		}
		seen[one.Type] = struct{}{}
		sum += one.N
	}
	return c.Total.AtLeast || (sum <= c.Total.N && c.Total.N-sum >= c.OmittedTypes)
}

// The bounds of a [LinkedEvidence]: how many linked resources it lists, and the bytes of each string of one. A resource with a longer string is not listed, and is counted as left out.
const (
	MaxLinkedEvidence     = 8
	maxLinkedRelationship = 64
	maxLinkedWord         = 128
	maxLinkedName         = 256
)

// LinksNotCheckedReason is the reason of a [LinkedEvidence] that was not read. It is the one reason, whatever kept the graph from answering.
const LinksNotCheckedReason = "notChecked"

// LinkedEvidence is the resources that keys link to the target of a destructive action, as the person who is asked can read them. It is information: it changes no button and blocks nothing. A question of a target that was read whole and has no
// link has none.
type LinkedEvidence struct {
	// Items is at most [MaxLinkedEvidence] of the linked resources.
	Items []LinkedResource `json:"items,omitempty"`
	// Omitted is how many linked resources Items leaves out.
	Omitted int `json:"omitted,omitempty"`
	// Partial says that not every linked resource was read.
	Partial bool `json:"partial,omitempty"`
	// Reason is [LinksNotCheckedReason] when nothing was read, and then there is no other member.
	Reason string `json:"reason,omitempty"`
}

// LinkedResource is one resource that a key links to the target. Every string but the direction is a plugin's: it is drawn as data and never as the host's words.
type LinkedResource struct {
	// Direction is "from", "to" or "same", seen from the target. A hidden resource has none: the graph gives no direction of a link to what it does not show.
	Direction    string `json:"direction,omitempty"`
	Relationship string `json:"relationship"`
	Plugin       string `json:"plugin"`
	Type         string `json:"type"`
	Connection   string `json:"connection,omitempty"`
	Name         string `json:"name,omitempty"`
	// Hidden is a resource the person cannot read: its plugin and type are told, and no name or connection.
	Hidden bool `json:"hidden,omitempty"`
}

// LinksNotChecked is the answer of a graph that read nothing.
func LinksNotChecked() LinkedEvidence {
	return LinkedEvidence{Items: nil, Omitted: 0, Partial: false, Reason: LinksNotCheckedReason}
}

// Consistent says whether the evidence can be true of one target. The consent window refuses a question that holds one that cannot, so the host must never send one: it has a reason and nothing else, or it lists, leaves out or did not read
// something; it lists no more than the bound; each listed resource has its relationship, plugin and type within their bounds; and it has a direction and a name, or it is hidden and has no direction, name or connection.
func (e LinkedEvidence) Consistent() bool {
	if e.Reason != "" {
		return e.Reason == LinksNotCheckedReason && len(e.Items) == 0 && e.Omitted == 0 && !e.Partial
	}
	if e.Omitted < 0 || len(e.Items) > MaxLinkedEvidence || (len(e.Items) == 0 && e.Omitted == 0 && !e.Partial) {
		return false
	}
	within := func(text string, limit int) bool { return text != "" && len(text) <= limit }
	for _, one := range e.Items {
		if !within(one.Relationship, maxLinkedRelationship) || !within(one.Plugin, maxLinkedWord) || !within(one.Type, maxLinkedWord) ||
			len(one.Connection) > maxLinkedWord || len(one.Name) > maxLinkedName {
			return false
		}
		if one.Hidden {
			if one.Direction != "" || one.Name != "" || one.Connection != "" {
				return false
			}
		} else if (one.Direction != "from" && one.Direction != "to" && one.Direction != "same") || one.Name == "" {
			return false
		}
	}
	return true
}

// Confirmation describes one host-admitted request awaiting an approver's answer. It is what the consent window shows a person, field for
// field: its JSON is the prompt the window decodes, so a member is not renamed, retyped or dropped without the window. A question of kind
// automation is the one that the window is never shown: it is put to the approver of the grant that asks, and the window refuses a kind it does not know.
//
// Message is a plugin's words where ProviderDeclared, and the host's otherwise. In the host's, each line ahead of the first empty line is a consequence that the window keeps in the open; what
// follows that line explains, and the window puts it behind a help glyph.
type Confirmation struct {
	ID             string `json:"id"`
	MCPName        string `json:"mcpName"`
	PluginID       string `json:"pluginID"`
	PluginName     string `json:"pluginName"`
	ConnectionID   string `json:"connectionID"`
	ConnectionName string `json:"connectionName"`
	// Connection is the connection of the question where it is not ConnectionID of the plugin, or of the owner of a borrowed one. ConnectionTile is its tile,
	// and ConnectionEnvironment the word of its environment.
	Connection            ConnectionRef          `json:"-"`
	ConnectionTile        *ConnectionTile        `json:"connectionTile,omitempty"`
	ConnectionEnvironment *ConnectionEnvironment `json:"connectionEnvironment,omitempty"`
	// TitleParts is the title in its parts, where it has a value. Title is the same as one text, with long values cut.
	TitleParts []TitlePart `json:"titleParts,omitempty"`
	// TypeTarget is set where the target is a type and no object of it.
	TypeTarget *TypeTarget `json:"typeTarget,omitempty"`
	// ShowConnectionID says that the name of the connection does not say which one it is: the window draws its id beside it.
	ShowConnectionID bool `json:"showConnectionID,omitempty"`
	// ArgumentsJSON stays text so JavaScript cannot round numbers before display.
	ArgumentsJSON   string            `json:"argumentsJSON"`
	RequestedAt     time.Time         `json:"requestedAt"`
	Kind            string            `json:"kind"`
	CredentialID    string            `json:"credentialID"`
	SessionID       string            `json:"sessionID"`
	InvocationID    string            `json:"invocationID"`
	Target          invocation.Target `json:"target"`
	PolicyRevision  uint64            `json:"policyRevision"`
	CatalogRevision uint64            `json:"catalogRevision"`
	Stage           string            `json:"stage"` // group, exact, settings, credential, plugin-install, command, action-batch, resource-delete or end-operations
	Title           string            `json:"title"`
	Message         string            `json:"message"`
	Label           string            `json:"label"`
	// StoppedAt is when a person stopped an equal change of an agent, which may still run. The host sets it, on the question about that change alone.
	StoppedAt *time.Time `json:"stoppedAt,omitempty"`
	// TypedName is what a person types before the yes works, of a deletion that takes much with it, and of a plugin's destructive action on many; empty where nothing is typed. The host sets it.
	TypedName        string `json:"typedName,omitempty"`
	Effect           string `json:"effect"`
	ProviderDeclared bool   `json:"providerDeclared"`
	DescriptorDigest string `json:"descriptorDigest"`
	Generation       string `json:"generation"`
	Incarnation      string `json:"incarnation"`
	// CreatedAt is when the object of an agent's change was made, where the host read that before it asked.
	CreatedAt *time.Time `json:"createdAt,omitempty"`
	// GrantID is the id of the grant of the automation that asks. The host sets it from the admitted caller, for a question of kind automation, and it is
	// absent from every other question, so that the JSON of those is what it always was.
	GrantID string   `json:"grantID,omitempty"`
	Subject *Subject `json:"subject,omitempty"`
	Origin  *Origin  `json:"origin,omitempty"`
	// PageOf is the plugin whose page asked the question, when a page started the run (the run lane: an action or an apply). The host sets it from the lane the call came
	// on, never from the request; empty for every other question.
	PageOf string `json:"pageOf,omitempty"`
	// PageName is what that plugin's manifest calls it, where it calls it anything but its id.
	PageName string `json:"pageName,omitempty"`
	// Borrowed is set on a question about an action that runs on a connection of another plugin than the one whose action it is.
	// The host sets it from the manifests, never from the request.
	Borrowed *Borrowed `json:"borrowed,omitempty"`
	// Parameters is set on a question about an action that takes parameters: everything it runs with, one entry for each parameter sent and each
	// default, by its path; empty, and there, where it takes some and has none of either. ArgumentsJSON stays what runs. A borrowed question has them
	// in [Borrowed.Given].
	Parameters []Given     `json:"parameters,omitzero"`
	Context    *RunContext `json:"context,omitempty"`
	// DependentCounts is what the graph counted of what depends on the one target of a destructive action that a window started. The host sets it and no other caller does: a question of an agent, an automation
	// or a write has none, so that the JSON of those is what it always was. A batch carries its counts for each target with the target, and not here.
	DependentCounts *DependentCounts `json:"dependentCounts,omitempty"`
	// LinkedEvidence is the resources that keys link to that one target, set on the same questions as DependentCounts and no others. A batch carries it for each target with the target.
	LinkedEvidence *LinkedEvidence `json:"linkedEvidence,omitempty"`
	// Operations is what the end of the host, a plugin or a connection would cut off: the question of the stage end-operations, which has no other fact.
	// Stopping says that they were asked to stop and that the window shows the wait for them.
	Operations []EndedOperation `json:"operations,omitempty"`
	Stopping   bool             `json:"stopping,omitempty"`
	// AlsoEnds words what else ends with them, as "2 terminals, 1 port forward".
	AlsoEnds string `json:"alsoEnds,omitempty"`
	// Unsaved says that a yes loses unsaved changes, which the title says: the safe answer is then to keep editing. Such a question may have no operation.
	Unsaved bool `json:"unsaved,omitempty"`
	// Discards is the names of the tabs whose changes a yes loses, where the title only counts them.
	Discards []string `json:"discards,omitempty"`
	// Facts are the rows of a question of the host's about data sources or a credential, and Detail the whole of it in lines, for the details.
	Facts  []Fact `json:"facts,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Planned is what a run on chosen objects would write on a borrowed connection. Only its question has it.
	Planned *Planned `json:"planned,omitempty"`
}

// EndedOperation is one running operation of a question about an end. The title is a plugin's text, the state the host's word.
type EndedOperation struct {
	Title string `json:"title"`
	State string `json:"state"`
	// Plugin is what the host's records call the plugin that runs it, and Where the connection.
	Plugin string `json:"plugin"`
	Where  string `json:"where,omitempty"`
	// Connection is the connection that Where names, Tile its tile and Environment the word of its environment.
	Connection  ConnectionRef          `json:"-"`
	Tile        *ConnectionTile        `json:"tile,omitempty"`
	Environment *ConnectionEnvironment `json:"environment,omitempty"`
}

// EndChange is what is new for the open window of a question about an end: the operations and the title that counts them, and with Raise a
// person who asked again, for whom the window comes to the front.
type EndChange struct {
	Raise      bool             `json:"raise,omitempty"`
	Title      string           `json:"title"`
	Operations []EndedOperation `json:"operations"`
}

// Planned is the host's own writing of a plugin's plan: each object it would write and each line of what changes there,
// taken from the objects the host itself read. The plugin's words are only Warnings and the reasons it gave.
type Planned struct {
	// Dangers are what the host says first: a whole block that is removed, what is secret, a right of access, or a count brought to nothing.
	Dangers []string `json:"dangers,omitempty"`
	// Targets are the objects that are written, in this order.
	Targets []PlannedTarget `json:"targets"`
	// Left are the chosen objects that are not changed.
	Left []PlannedLeft `json:"left,omitempty"`
	// Stops says that one object that is not written stops the rest.
	Stops bool `json:"stops,omitempty"`
	// Warnings are the plugin's own words.
	Warnings []string `json:"warnings,omitempty"`
	// OwnAccess says that the plugin that acts serves connections of its own: what it does there is not in this list.
	OwnAccess bool `json:"ownAccess,omitempty"`
	// Again says that the question takes the place of one whose yes came after the plan had changed.
	Again bool `json:"again,omitempty"`
	// OfHost says that the host made the plan, from the dry runs of a fix of several findings: the reasons of what is
	// left are its own words.
	OfHost bool `json:"ofHost,omitempty"`
}

// PlannedTarget is one object of a plan.
type PlannedTarget struct {
	Kind  string   `json:"kind"`
	ID    string   `json:"id"`
	Scope []string `json:"scope,omitempty"`
	// Chosen says that the person chose it: one that they did not is changed as well.
	Chosen bool `json:"chosen"`
	// Changes are empty where the object already holds what the plan would write.
	Changes []Change `json:"changes,omitempty"`
	// Parameters are what the object's own action is run with, and Notes what the host and the check say of it: of a
	// fix of several findings only.
	Parameters []Given  `json:"parameters,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

// PlannedLeft is a chosen object that a plan leaves as it is. Reason is the plugin's, empty where it said nothing of it.
type PlannedLeft struct {
	Kind   string   `json:"kind"`
	ID     string   `json:"id"`
	Scope  []string `json:"scope,omitempty"`
	Reason string   `json:"reason,omitempty"`
}

// Borrowed names the two plugins of a question about an action on a borrowed connection.
type Borrowed struct {
	// Asks is the plugin whose action runs, and Owner the plugin whose connection it runs on: each the name its manifest
	// gives it, which is the plugin's own text and may be empty, and apart from it the id, which no other plugin can claim.
	Asks    string `json:"asks"`
	AsksID  string `json:"asksID"`
	Owner   string `json:"owner"`
	OwnerID string `json:"ownerID"`
	// Given is everything the action was given, a parameter for each, in the order of their names. Its descriptor names no
	// object, so this is all that the host can say of what the run is about.
	Given []Given `json:"given,omitempty"`
	// Reach is the types that the grant lets the action change on the connection, or read where it only reads: by the owner's
	// name for each, or its key where the host has none. It is read from the grant and the owner's catalog, never from the
	// action's words. Which objects of them a run touches, and how many, nothing bounds. Empty: not known.
	Reach []string `json:"reach,omitempty"`
}

// Given is one parameter of a borrowed run as its question says it.
type Given struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Default says that nothing was sent for it and the action uses this value, which its schema states.
	Default bool `json:"default,omitempty"`
	// Label is the title that the action's schema gives the parameter, where it gives one: what the form called it.
	Label string `json:"label,omitempty"`
	// Unset says that nothing was sent for it and its schema states no default: the action picks, and there is no value to show.
	Unset bool `json:"unset,omitempty"`
}

// Approver puts one [Confirmation] to whoever may say yes to it, and reports whether they did. On the desktop it is the consent window,
// which shows the question to the person who is at the host; a build with no native surface has none. An automation has its own: the approver
// of its grant answers where a person cannot, and is never asked the person's questions. Approve stops when ctx ends and never returns approved
// together with an error: an answer that did not come is a no.
type Approver interface {
	Approve(ctx context.Context, c Confirmation) (approved bool, err error)
}
