package terminal

// Size is the size of a terminal in cells.
type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Mouse tracking bits (TerminalModes.MouseTracking) and encodings (TerminalModes.MouseEncoding).
const (
	// MouseClick is the click tracking of ?9 and ?1000, MouseDrag the button-motion tracking of ?1002 and
	// MouseAnyMotion the all-motion tracking of ?1003.
	MouseClick     = 1
	MouseDrag      = 2
	MouseAnyMotion = 4

	// MouseX10 is the default encoding, MouseUTF8 is ?1005, MouseSGR is ?1006 and MouseURXVT is ?1015.
	MouseX10   = 0
	MouseUTF8  = 1
	MouseSGR   = 2
	MouseURXVT = 3
)

// TerminalModes are the input modes the programs of a terminal have switched on, read from its output by the
// host (the program that set them is not asked): what an emulator that starts from a replay needs to be told
// before the replay, because the bytes that set them may be older than the replay. The host reads the modes of
// every terminal it runs, so Known is always true here.
//
//nolint:revive // The name is the SDK's own for the same facts.
type TerminalModes struct {
	Known bool `json:"known"`
	// AltScreen is the alternate screen (?47, ?1047, ?1049).
	AltScreen bool `json:"alt_screen"`
	// BracketedPaste is ?2004, ApplicationCursor is ?1 (cursor keys send SS3 sequences), FocusEvents is ?1004
	// and CursorHidden is ?25 reset.
	BracketedPaste    bool `json:"bracketed_paste"`
	ApplicationCursor bool `json:"application_cursor"`
	FocusEvents       bool `json:"focus_events"`
	CursorHidden      bool `json:"cursor_hidden"`
	// MouseTracking is a set of the Mouse bits above and MouseEncoding is one of the encodings.
	MouseTracking int `json:"mouse_tracking"`
	MouseEncoding int `json:"mouse_encoding"`
	// KittyKeyboard is the stack of the kitty keyboard protocol's flags of the screen that is showing, bottom
	// first, at most 16 entries; empty when the protocol is not in use.
	KittyKeyboard []int `json:"kitty_keyboard"`
}
