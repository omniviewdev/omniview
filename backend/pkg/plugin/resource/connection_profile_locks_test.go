package resource

import "context"

// testProfileLock lets a test hold the profile lock of a plugin, or ask whether it is held.
type testProfileLock struct {
	locks    *profileLocks
	pluginID string
}

func (locks *profileLocks) plugin(pluginID string) testProfileLock {
	return testProfileLock{locks: locks, pluginID: pluginID}
}

func (of testProfileLock) Lock() { _, _ = of.locks.take(context.Background(), of.pluginID) }

func (of testProfileLock) TryLock() bool {
	// A context that has ended takes a free lock and waits for none.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := of.locks.take(ended, of.pluginID)
	return err == nil
}

func (of testProfileLock) Unlock() {
	of.locks.mu.Lock()
	lock := of.locks.of[of.pluginID]
	of.locks.mu.Unlock()
	lock.release()
}
