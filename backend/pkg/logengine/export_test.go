package logengine

// Used is the bytes that the engine counts for its logs.
func (e *Engine) Used() int64 { return e.used.Load() }

// The bounds that the tests cross.
const (
	MaxBlockLines = maxBlockLines
	MaxBlockText  = maxBlockText
	HoldTime      = holdTime
	LongestWait   = longestWait
	MaxHeld       = maxHeld
	MaxHeldText   = maxHeldText
)
