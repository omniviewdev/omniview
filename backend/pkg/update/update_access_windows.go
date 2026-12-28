package update

import "os"

// writableByUser guards the inside of a macOS bundle, which Windows never has.
func writableByUser(string) bool { return true }

// directoryIsWritable creates a probe file: Windows permissions cannot be read reliably any other way.
func directoryIsWritable(dir string) bool {
	probe, err := os.CreateTemp(dir, ".omniview-update-probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	return closeErr == nil && removeErr == nil
}
