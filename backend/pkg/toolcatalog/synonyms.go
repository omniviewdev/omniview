package toolcatalog

// The words a person uses for what an entry calls otherwise. The host owns them: they are the verbs and the states of any
// plugin's resources. The words for a kind are the plugin's, in the names and keywords of its types and actions.

// What an entry calls the deletion, the change and the run of a thing.
const (
	saidDelete = "delete"
	saidUpdate = "update"
	saidRun    = "run"
)

// sameAs are the words of entries that word says too, or none.
func sameAs(word string) []string {
	switch word {
	case "remove", "kill", "destroy":
		return []string{saidDelete}
	case "start":
		return []string{saidRun}
	case "edit", "change", "modify":
		return []string{saidUpdate}
	case "wrong", "failing", "failed", "broken", "unhealthy", "problem", "problems":
		return []string{opHealth, opEvents}
	case "crash", "crashed", "crashing":
		return []string{opLogs, opEvents}
	case "cpu", "memory", "usage":
		return []string{opMetrics}
	default:
		return nil
	}
}
