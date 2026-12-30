package checks

import (
	"encoding/json"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// JudgeState is what a finding is when it is judged now.
type JudgeState string

const (
	// JudgeFires says the check fires on the subject as it is.
	JudgeFires JudgeState = "fires"
	// JudgeClear says the check judged the subject as it is, and does not fire on it.
	JudgeClear JudgeState = "clear"
	// JudgeGone says a type that is read in full does not have the subject.
	JudgeGone JudgeState = "gone"
	// JudgeUnproven says nothing can be said of the finding: Reason says why.
	JudgeUnproven JudgeState = "unproven"
)

// JudgeReason says why nothing is proven of a finding. The reasons of coverage are among them, each as it is
// written there, and say the type of the subject is not read in full.
type JudgeReason string

const (
	// JudgeNoFinding says no finding with the id is held.
	JudgeNoFinding JudgeReason = "no-finding"
	// JudgeOff says checks are off for the connection.
	JudgeOff JudgeReason = "off"
	// JudgeStopped says the connection is not connected.
	JudgeStopped JudgeReason = "stopped"
	// JudgeWithdrawn says the check does not run on the connection any more.
	JudgeWithdrawn JudgeReason = "withdrawn"
	// JudgeQuarantined says the check is quarantined on the connection.
	JudgeQuarantined JudgeReason = "quarantined"
	// JudgeUndecided says the check could not decide on the subject, or may not read it.
	JudgeUndecided JudgeReason = "undecided"
)

// Judgement is a finding judged now.
//
// A subject is known by its durable key or its address, so what is judged may be an object made again under the name.
// Where both incarnations are known and differ, a check that does not fire answers JudgeGone, and one that fires
// speaks of the new object, which Reference is of: a caller bound to an object compares Reference.Incarnation with the
// one it is bound to. A newer Version is no proof that anything wrote the object: what the host reads of it can change
// too, as when less of it is read.
type Judgement struct {
	State JudgeState
	// Reason is set for JudgeUnproven alone.
	Reason JudgeReason
	// Reference, Version and BodyRevision are of the subject that was judged. A subject that is gone has the reference
	// of the finding.
	Reference    resourcev2.ResourceReference
	Version      uint64
	BodyRevision string
	// Check, CheckTitle and Declared are the id, the title and the fixes of the check that judged, and Part the part of
	// the subject it judged. All are unset for a subject that was not judged.
	Check      string
	CheckTitle string
	Declared   []check.Fix
	Part       *resourcev2.Part
	// Result is what the check gave, for a subject that was judged.
	Result check.Result
	// Fixes are what the action fixes of a check that fires would call. Their params hold what the subject holds,
	// unredacted: a caller refuses what is withheld in them before it keeps or shows one.
	Fixes []eval.FixCall
	// Clocked says the check reads the clock: what it says of an object that did not change can change.
	Clocked bool
	// Sensitive says the type of the subject may hold secrets: no fix of it is bound.
	Sensitive bool
	// LentTo is the plugin of the check where the type is lent to it: what its fixes run is an action of the
	// connection's own plugin that this one suggests. LentWrites says that the loan holds the write of the type now,
	// without which no fix of such a check is bound.
	LentTo     string
	LentWrites bool
	// LentActions are the connection's plugin's actions that its manifest names for others' fixes, where the write is
	// lent.
	LentActions []string
	// CheckVersion and Params are the version of the check and the values of its params that judged.
	CheckVersion string
	Params       map[string]json.RawMessage
	// DataFrom is the time that the oldest signal data a check reads goes to, zero for a check that reads none: what
	// was judged says nothing of a write made after it.
	DataFrom time.Time
}
