package agentcontext

import resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"

// PageKind is what the page on screen is, as the host says it.
type PageKind string

// The kinds of page.
const (
	PageList          PageKind = "list"
	PageFilterList    PageKind = "filter-list"
	PageDetail        PageKind = "detail"
	PageOverview      PageKind = "overview"
	PageCustom        PageKind = "custom"
	PageGraph         PageKind = "graph"
	PageExtensionView PageKind = "extension-view"
	PageHost          PageKind = "host"
)

// PanelTool is the tool that the bottom panel shows.
type PanelTool string

// The tools of the bottom panel.
const (
	PanelLogs       PanelTool = "logs"
	PanelTerminal   PanelTool = "terminal"
	PanelProblems   PanelTool = "problems"
	PanelOperations PanelTool = "operations"
	PanelActivity   PanelTool = "activity"
	PanelPorts      PanelTool = "ports"
)

// SubjectKind is the arm of a [Subject].
type SubjectKind string

// The arms of a subject. A type names a kind of resource and has no form in the SDK.
const (
	SubjectResource   SubjectKind = "resource"
	SubjectConnection SubjectKind = "connection"
	SubjectType       SubjectKind = "type"
)

// Record is one window's record of the page on screen, as the TypeScript PageContextV1 writes it
// (ui-next/shell/core/context). Every text in it is untrusted. A record is not changed once it is made: it is shared
// by everyone who reads it.
type Record struct {
	// Visit changes when another tab is shown.
	Visit int64
	Page  Page
	// Connection is the connection that the page is read in, and empty for a page read in none.
	Connection string
	Subject    *Subject
	Focus      *Subject
	Selection  *Selection
	Scope      []ScopeDimension
	Panel      *Panel
	Unsaved    bool
}

// Page is the page on screen.
type Page struct {
	Plugin       string
	Contribution string
	Kind         PageKind
	Title        string
	Crumbs       []string
}

// Subject is one thing that the person points at. A resource has a Reference and may have a Part, a connection has
// neither, and a type has a Plugin, a Provider and a Type.
type Subject struct {
	Kind SubjectKind
	resourcev2.Subject
	Plugin   string
	Provider string
	Type     string
	// AddressKey is [resourcev2.AddressKey] of a resource's address, computed by the host, and empty for the other arms.
	AddressKey string
	// Label is what the page calls the subject. It never finds anything.
	Label string
}

// Selection is how many rows are selected and the first of them that can be named, each a resource.
type Selection struct {
	Count    int64
	Subjects []Subject
}

// ScopeDimension is one dimension of the scope that the page is read in.
type ScopeDimension struct {
	Dimension string
	Values    []string
	// Omitted is how many chosen values are not in Values.
	Omitted int64
}

// Panel is what the bottom panel shows. Its subject is a resource or a connection.
type Panel struct {
	Tool    PanelTool
	Subject *Subject
}
