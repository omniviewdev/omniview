// Package runs keeps one file for each create that a person or an agent began. The file is saved before the create is sent,
// and before anything about it is shown, so that it is never sent twice and never told wrongly after a restart. The input,
// the object and the sentences of a plugin are in no file.
package runs

import (
	"slices"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// format is the one that this version writes.
	format = 1

	// LaneMutate is a create by the older call. Nobody can ask how it ended.
	LaneMutate = "mutate"
	// LaneWrite is a create that can be looked at again. Only such a run is ever observed.
	LaneWrite = "write"

	ByPerson = "person"

	EndedByPlugin  = "plugin"
	EndedByHost    = "host"
	EndedByPerson  = "person"  // Pressed "Stop checking".
	EndedByRemoved = "removed" // Deleted the connection, or removed the plugin.

	// PausedRestart and PausedLooking are pauses of the host. The others are resourcev2.PausedSignIn and so on.
	PausedRestart = "restart"
	PausedLooking = "looking"

	// CodeClosed is the Code of a run of LaneMutate that was open when Omniview was closed.
	CodeClosed = "OMNIVIEW_CLOSED"
)

// File is one run, as it lies on the disk. It has no sentence of a plugin: texts go through StripInput first.
type File struct {
	Format int    `json:"format"`
	RunID  string `json:"runId"`
	Press  string `json:"press"`
	// Asked is Store.Asked of the content. It is never empty.
	Asked  string               `json:"asked"`
	Plugin string               `json:"plugin"`
	By     string               `json:"by"` // ByPerson, or agent:<client>.
	Began  int64                `json:"beganMs"`
	Lane   string               `json:"lane"`
	Head   resourcev2.WriteHead `json:"head"`
	// Effects are the declared side effects as the question showed them. None says "not declared or not told".
	Effects   []resourcev2.SideEffect       `json:"effects,omitempty"`
	System    string                        `json:"system,omitempty"` // Digest of Connection.Target.
	Hint      string                        `json:"hint,omitempty"`   // Digest of the NativeAuthorityHint of the type.
	Moved     string                        `json:"moved,omitempty"`  // ID of the last move of the connection that a person had answered.
	Open      bool                          `json:"open"`
	Outcome   string                        `json:"outcome,omitempty"`
	Effect    string                        `json:"effect"`
	Usable    bool                          `json:"usable,omitempty"`
	Paused    string                        `json:"paused,omitempty"`
	Waits     []string                      `json:"waits,omitempty"`
	Code      string                        `json:"code,omitempty"`  // Of the reason. Its sentence is never here.
	Paths     []string                      `json:"paths,omitempty"` // Of the fields that were named.
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	// Named is the name that the server gave, where the person gave none, as TakeName keeps it. It stays when Reference goes, and Called spells it.
	Named     string                 `json:"named,omitempty"`
	Objects   []resourcev2.RunObject `json:"objects,omitempty"`
	More      uint32                 `json:"more,omitempty"`
	Cut       uint32                 `json:"cut,omitempty"` // Objects that this file had no room for. More are those that the plugin left out.
	Complete  bool                   `json:"complete,omitempty"`
	Warnings  []string               `json:"warnings,omitempty"`
	Handle    *Handle                `json:"handle,omitempty"`
	Looks     int                    `json:"looks,omitempty"`
	FirstLook int64                  `json:"firstLookMs,omitempty"`
	Heard     int64                  `json:"heardMs"`
	// Ended stays when an ended run is found again and opens, so an open run that has it reads "Found again".
	Ended   int64  `json:"endedMs,omitempty"`
	EndedBy string `json:"endedBy,omitempty"`
	// Dismissed: a person closed the line of this ended run, so no page lists it. Its press stays known, and Activity has it.
	Dismissed bool `json:"dismissed,omitempty"`

	// unsaved says that the disk has an older state than this one.
	unsaved bool
}

// Handle finds the work of a run again. It is private: no screen, log or agent gets it, and it does not print itself.
type Handle struct {
	Format uint32 `json:"format"`
	Data   []byte `json:"data"`
}

func (Handle) String() string   { return "handle" }
func (Handle) GoString() string { return "handle" }

// clone shares nothing with f that a caller could change.
func (f File) clone() File {
	f.Head.Target.Scope = slices.Clone(f.Head.Target.Scope)
	for i := range f.Head.Target.Scope {
		if values := f.Head.Target.Scope[i].Values; values != nil {
			f.Head.Target.Scope[i].Values = new(slices.Clone(*values))
		}
	}
	f.Effects = slices.Clone(f.Effects)
	f.Waits = slices.Clone(f.Waits)
	f.Paths = slices.Clone(f.Paths)
	f.Reference = cloneReference(f.Reference)
	f.Objects = slices.Clone(f.Objects)
	for i := range f.Objects {
		f.Objects[i].Reference = cloneReference(f.Objects[i].Reference)
	}
	f.Warnings = slices.Clone(f.Warnings)
	if f.Handle != nil {
		f.Handle = &Handle{Format: f.Handle.Format, Data: slices.Clone(f.Handle.Data)}
	}
	return f
}

func cloneReference(r *resourcev2.ResourceReference) *resourcev2.ResourceReference {
	if r == nil {
		return nil
	}
	out := *r
	out.Address.Scope = slices.Clone(r.Address.Scope)
	if r.Incarnation != nil {
		out.Incarnation = new(*r.Incarnation)
	}
	return &out
}
