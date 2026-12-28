package resource

import "context"

// Lock, TryLock and Unlock let a test hold a profile lock, or ask whether one is held.
func (lock profileLock) Lock() { _ = lock.take(context.Background()) }

func (lock profileLock) TryLock() bool {
	select {
	case lock <- struct{}{}:
		return true
	default:
		return false
	}
}

func (lock profileLock) Unlock() { lock.release() }
