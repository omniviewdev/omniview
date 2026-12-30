package plugin

import (
	"context"
	"errors"
	"strings"

	"github.com/omniviewdev/omniview/internal/credentialstore"
)

// The hook of the changes of the credential records. Who changes something only wakes the one goroutine that runs the hook
// (noteChange): it takes no lock and waits for nothing, so that a listener that reads the records, blocks or panics never
// reaches the writer. Changes that are noted while the hook runs have it run once more.

// OnCredentialChange installs the hook of resource.CredentialFactsSource. It is set once, before plugin operations begin, and
// a manager with no credential records has nothing that changes. The hook's goroutine ends with the manager (Shutdown).
func (pm *pluginManager) OnCredentialChange(hook func()) {
	if stored := pm.credentialBinds.stored; stored != nil {
		stored.records.onChange(hook)
	}
}

// credentialDeclarationsChanged notes that a plugin's declarations were bound or unbound.
func (pm *pluginManager) credentialDeclarationsChanged() {
	if stored := pm.credentialBinds.stored; stored != nil {
		stored.records.noteChange()
	}
}

func (c *CredentialRecords) onChange(hook func()) {
	wake, quit := make(chan struct{}, 1), make(chan struct{})
	c.wake, c.quit = wake, quit
	go func() {
		for {
			select {
			case <-quit:
				return
			case <-wake:
				// Both may be ready, and a select picks either: nothing runs after the end.
				select {
				case <-quit:
					return
				default:
				}
				c.runChangeHook(hook)
			}
		}
	}()
}

// runChangeHook runs the hook, and keeps a panic in it from ending the host. Nothing of what was raised is logged.
func (c *CredentialRecords) runChangeHook(hook func()) {
	defer func() {
		if recover() != nil {
			c.logger.Errorw(context.Background(), "credential change hook panicked")
		}
	}()
	hook()
}

// noteChange notes that the records, or the declarations they are read with, may have changed. Records that nothing watches
// have no channel, and the note goes nowhere.
func (c *CredentialRecords) noteChange() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// noteWrite notes a write of the record under the id that the store made, or may have made (ErrIO does not say). A write
// that the store refused whole is no change, and neither is one of the lease journal, which holds no credential.
func (c *CredentialRecords) noteWrite(id string, err error) {
	may := err == nil || errors.Is(err, credentialstore.ErrCommitIncomplete) || errors.Is(err, credentialstore.ErrIO)
	if may && !strings.HasPrefix(id, journalIDPrefix) {
		c.noteChange()
	}
}

// stopChanges ends the hook's goroutine once the hook that it may be in returns. It does not wait for that.
func (c *CredentialRecords) stopChanges() {
	if c.quit != nil {
		c.stop.Do(func() { close(c.quit) })
	}
}
