package wkperf

// PluginProcess is the process of one running plugin. Every build has it: the host names it where it lists them.
type PluginProcess struct {
	ID  string
	PID int
}
