package graphhistory

import (
	"fmt"
	"io"
)

// historySelfCheckEnv, set to 1, makes the host say whether its build has a history, and end before it starts anything. scripts/hostmod
// asks it of a build that links a history provider: a provider that is linked and does not register itself (its registering file may be
// left out of the build by a build constraint, the platform or cgo) is a build without a history, which the list of the binary's
// dependencies cannot tell.
const historySelfCheckEnv = "OMNIVIEW_HISTORY_SELF_CHECK"

// SelfCheck answers the self-check, and reports whether it was asked for.
func SelfCheck(getenv func(string) string, out io.Writer) bool {
	if getenv(historySelfCheckEnv) != "1" {
		return false
	}
	_, _ = fmt.Fprintf(out, "history-in-build=%t\n", InBuild())
	return true
}
