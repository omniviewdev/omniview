// Package testexec writes the files a test then executes.
package testexec

import (
	"os"
	"syscall"
)

// WriteFile is os.WriteFile for a file that is then executed, while the tests beside this one start processes. A fork
// taken while the file is open for writing hands the descriptor to the child, which holds it until its own exec, and
// executing the file meanwhile fails with "text file busy" (Go issue 22315). The lock that every fork takes is held,
// so none happens while the file is open.
func WriteFile(name string, data []byte, perm os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(name, data, perm)
}
