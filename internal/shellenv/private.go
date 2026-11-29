package shellenv

import "strings"

// hostPrivatePrefixes and hostPrivateNames are the variables of the launch environment that are not the
// user's and have no place in a terminal's:
//
//   - the host's own: OMNIVIEW_*, PLUGIN_*, GOWORK (the host keeps its plugin builds apart from the user's
//     Go workspace with GOWORK=off, which must not reach the user's go commands), and what a dev supervisor
//     hands the host (WAILS_*, which include the MCP bearer token, and FRONTEND_DEVSERVER_URL);
//   - what describes the terminal or multiplexer the host was launched from, which is not this terminal:
//     its size (COLUMNS, LINES), its multiplexer (TMUX, TMUX_PANE, STY) and its emulator (VTE_VERSION,
//     TERM_SESSION_ID, ITERM_*, LC_TERMINAL*, KITTY_*, WEZTERM_*, ALACRITTY_*, GHOSTTY_*, VSCODE_*,
//     TERMINAL_EMULATOR, WT_SESSION, WT_PROFILE_ID): a shell that finds ITERM_SESSION_ID loads iTerm's
//     integration and writes its escape sequences into this terminal.
//
// The shell does not start from the process environment at all, so nothing the host sets after it launched is in
// it. This list keeps out what the host was LAUNCHED with that is not the user's: a dev supervisor hands the host
// its MCP bearer token (WAILS_MCP_TOKEN) at launch, and the WAILS_ prefix keeps it out of the shell and of the
// login probe.
//
//nolint:gochecknoglobals // Fixed tables of names, read only.
var (
	hostPrivatePrefixes = []string{
		"OMNIVIEW_", "PLUGIN_", "WAILS_", "ITERM_", "KITTY_", "WEZTERM_", "ALACRITTY_", "GHOSTTY_", "VSCODE_", "LC_TERMINAL",
	}
	hostPrivateNames = map[string]bool{
		"GOWORK": true, "FRONTEND_DEVSERVER_URL": true,
		"COLUMNS": true, "LINES": true, "TMUX": true, "TMUX_PANE": true, "STY": true,
		"VTE_VERSION": true, "TERM_SESSION_ID": true, "TERMINAL_EMULATOR": true, "WT_SESSION": true, "WT_PROFILE_ID": true,
	}
)

// HostPrivate says whether key is a variable of the launch environment that is not the user's.
func HostPrivate(key string) bool {
	if hostPrivateNames[key] {
		return true
	}
	for _, prefix := range hostPrivatePrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// withoutHostPrivate is base without the host's own variables: the environment the user's login shell and dotfiles
// start from.
func withoutHostPrivate(base []string) []string {
	kept := make([]string, 0, len(base))
	for _, entry := range base {
		if key, _, _ := strings.Cut(entry, "="); !HostPrivate(key) {
			kept = append(kept, entry)
		}
	}
	return kept
}
