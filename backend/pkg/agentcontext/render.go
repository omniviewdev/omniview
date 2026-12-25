package agentcontext

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// maxAnswerBytes is the most that an answer is, whatever the room of the call.
	maxAnswerBytes = 8 << 10
	// maxTextBytes is the most of one name, title or label: the longest that the window sends is a title of 120 units.
	maxTextBytes = 512
	// maxSourceBytes is the longest text that is read to make one. A longer name is not shown: redaction reads a text
	// whole, and a cut one can hold half a credential. Every text of a record is shorter.
	maxSourceBytes = 4 << 10
	// quotedKind is what the envelope of the resource says the text is.
	quotedKind = "context"
)

// answer is what a read says. Its members are in the order that they are written.
type answer struct {
	Sharing      Sharing           `json:"sharing"`
	Window       string            `json:"window,omitempty"`
	Hidden       bool              `json:"hidden,omitempty"`
	OtherWindows []string          `json:"otherWindows,omitempty"`
	ObservedAt   string            `json:"observedAt,omitempty"`
	Page         *answerPage       `json:"page,omitempty"`
	Connection   *answerConnection `json:"connection,omitempty"`
	Subject      *answerSubject    `json:"subject,omitempty"`
	Focus        *answerSubject    `json:"focus,omitempty"`
	Scope        []answerScope     `json:"scope,omitempty"`
	Selection    *answerSelection  `json:"selection,omitempty"`
	Panel        *answerPanel      `json:"panel,omitempty"`
	Unsaved      *bool             `json:"unsaved,omitempty"`
	Withheld     *withheld         `json:"withheld,omitempty"`
	Truncated    *truncated        `json:"truncated,omitempty"`
	Note         string            `json:"note"`
	// record is the one that the answer is of.
	record *Record
}

type answerPage struct {
	Plugin       string   `json:"plugin,omitempty"`
	PluginName   string   `json:"pluginName,omitempty"`
	Kind         PageKind `json:"kind"`
	Contribution string   `json:"contribution,omitempty"`
	Title        string   `json:"title,omitempty"`
	Crumbs       []string `json:"crumbs,omitempty"`
}

type answerConnection struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type answerSubject struct {
	Kind SubjectKind `json:"kind"`
	// Connection is said of a subject that is not of the answer's connection.
	Connection string                        `json:"connection,omitempty"`
	Label      string                        `json:"label,omitempty"`
	Provider   string                        `json:"provider,omitempty"`
	Type       string                        `json:"type,omitempty"`
	Reference  *resourcev2.ResourceReference `json:"reference,omitempty"`
	Part       *resourcev2.Part              `json:"part,omitempty"`
	// ValuesHidden is said of a resource and of a type: whether only its address is shown.
	ValuesHidden *bool `json:"valuesHidden,omitempty"`
	// Health is said of the resource that is the subject or the focus: an [answerHealth], or why there is none.
	Health any `json:"health,omitempty"`
	// Signals is what the sources of signals say of that resource, on a read and never to a watch.
	Signals *answerSignals `json:"signals,omitempty"`
	// read is the subject whose signals are to be read, and nil where none are.
	read *Subject
	// plugin is the one plugin that the subject is of, and empty where it is not known which of two it is.
	plugin string
}

// named says that the subject is shown and no value of it is withheld.
func (s *answerSubject) named() bool { return s != nil && (s.ValuesHidden == nil || !*s.ValuesHidden) }

type answerScope struct {
	Dimension string   `json:"dimension,omitempty"`
	Values    []string `json:"values"`
	Omitted   int64    `json:"omitted,omitempty"`
}

type answerSelection struct {
	Count    int64            `json:"count"`
	Subjects []*answerSubject `json:"subjects"`
}

type answerPanel struct {
	Tool    PanelTool      `json:"tool"`
	Subject *answerSubject `json:"subject,omitempty"`
}

// withheld counts what the person's rules keep from the answer.
type withheld struct {
	Page     int `json:"page"`
	Subjects int `json:"subjects"`
}

// truncated counts what was cut for room.
type truncated struct {
	Subjects    int `json:"subjects"`
	Findings    int `json:"findings,omitempty"`
	Events      int `json:"events,omitempty"`
	Signals     int `json:"signals,omitempty"`
	ScopeValues int `json:"scopeValues,omitempty"`
	Crumbs      int `json:"crumbs,omitempty"`
	// Dimensions are the dimensions of the scope that are left out, with what they counted.
	Dimensions int  `json:"dimensions,omitempty"`
	Windows    int  `json:"windows,omitempty"`
	Title      bool `json:"title,omitempty"`
	// Names are the names of the plugin and of the connection that are left out.
	Names        int  `json:"names,omitempty"`
	Contribution bool `json:"contribution,omitempty"`
	Connection   bool `json:"connection,omitempty"`
}

// render writes the answer, cut to 8 KiB and to what fits. What is left when nothing more can be cut is written as it
// is: it holds no list.
func (a *answer) render(fits func([]byte) bool) ([]byte, error) {
	for {
		body, err := json.Marshal(a)
		if err != nil {
			return nil, err
		}
		if len(body) <= maxAnswerBytes && fits(body) || !a.cut() {
			return body, nil
		}
	}
}

// cut takes one more thing out of the answer and counts it: the selected subjects from the end, then the listed
// findings, the events and the signal values, the values of the scope, the crumbs and the panel's subject, and after them what the answer can still be read without: at the last the
// names, and then the identifiers, which are left out whole and never shortened. It answers false when there is nothing
// left to take.
func (a *answer) cut() bool {
	switch {
	case a.Selection != nil && len(a.Selection.Subjects) > 0:
		a.Selection.Subjects = a.Selection.Subjects[:len(a.Selection.Subjects)-1]
		a.Truncated.Subjects++
	case a.cutFinding():
	case a.cutSignal():
	case a.cutScopeValue():
	case a.Page != nil && len(a.Page.Crumbs) > 0:
		a.Page.Crumbs = a.Page.Crumbs[:len(a.Page.Crumbs)-1]
		a.Truncated.Crumbs++
	case a.Panel != nil && a.Panel.Subject != nil:
		a.Panel.Subject = nil
		a.Truncated.Subjects++
	case a.Focus != nil:
		a.Focus = nil
		a.Truncated.Subjects++
	case a.Subject != nil:
		a.Subject = nil
		a.Truncated.Subjects++
	case len(a.Scope) > 0:
		a.Truncated.Dimensions, a.Scope = len(a.Scope), nil
	case len(a.OtherWindows) > 0:
		a.Truncated.Windows, a.OtherWindows = len(a.OtherWindows), nil
	case a.Page != nil && a.Page.Title != "":
		a.Truncated.Title, a.Page.Title = true, ""
	case a.Page != nil && a.Page.PluginName != "":
		a.Truncated.Names, a.Page.PluginName = a.Truncated.Names+1, ""
	case a.Connection != nil && a.Connection.Name != "":
		a.Truncated.Names, a.Connection.Name = a.Truncated.Names+1, ""
	case a.Page != nil && a.Page.Contribution != "":
		a.Truncated.Contribution, a.Page.Contribution = true, ""
	case a.Connection != nil:
		a.Truncated.Connection, a.Connection = true, nil
	default:
		return false
	}
	return true
}

func (a *answer) cutScopeValue() bool {
	for i := len(a.Scope) - 1; i >= 0; i-- {
		if entry := &a.Scope[i]; len(entry.Values) > 0 {
			entry.Values = entry.Values[:len(entry.Values)-1]
			entry.Omitted++
			a.Truncated.ScopeValues++
			return true
		}
	}
	return false
}

// Quoted is an answer as the text of the resource: data in the envelope, with the host as its source. The relay quotes
// what a tool of the host answers in the same way.
func Quoted(body []byte) string {
	return agentout.Quote(agentout.Source{Plugin: ident.HostPlugin, Kind: quotedKind, Connection: ""}, string(body))
}

// shownText is a name, a title or a label as an agent is given it: on one line, without compressed data and credentials,
// and cleaned of what hides or moves other text.
func shownText(text string) string {
	if len(text) > maxSourceBytes {
		return ""
	}
	return strings.TrimSpace(agentout.Inline(agentout.RedactText(text), maxTextBytes))
}

// asIs says whether an identifier can be shown as it is. One that cannot is never shown rewritten: it would name
// nothing, or another thing.
func asIs(id string) bool {
	return agentout.ShownAsIs(id, MaxRecordBytes) && agentout.RedactText(id) == id
}

// shownID is an identifier as it is, or nothing.
func shownID(id string) string {
	if asIs(id) {
		return id
	}
	return ""
}

// namedAsIs says whether every text that names the subject can be shown as it is.
func namedAsIs(subject *Subject) bool {
	ids := []string{subject.Route.Connection}
	switch subject.Kind {
	case SubjectType:
		ids = append(ids, subject.Plugin, subject.Provider, subject.Type)
	case SubjectResource:
		address := subject.Reference.Address
		ids = append(ids, address.Provider, address.Authority, address.Type, address.ID)
		for _, entry := range address.Scope {
			ids = append(ids, entry.Dimension, entry.Value)
		}
		if incarnation := subject.Reference.Incarnation; incarnation != nil {
			ids = append(ids, *incarnation)
		}
		if part := subject.Part; part != nil {
			ids = append(ids, part.Kind, part.Name)
		}
	case SubjectConnection:
	}
	return !slices.ContainsFunc(ids, func(id string) bool { return !asIs(id) })
}
