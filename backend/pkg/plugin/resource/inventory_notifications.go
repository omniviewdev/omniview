package resource

import "sync"

// inventorySubscriptions invokes subscribers only after the committing method
// releases resource locks. Subscribers may immediately read the new inventory.
type inventorySubscriptions struct {
	callbacksMu    sync.Mutex
	nextCallbackID uint64
	callbacks      map[uint64]func()
}

func (s *inventorySubscriptions) OnInventoryChange(callback func()) func() {
	s.callbacksMu.Lock()
	s.nextCallbackID++
	id := s.nextCallbackID
	if s.callbacks == nil {
		s.callbacks = make(map[uint64]func())
	}
	s.callbacks[id] = callback
	s.callbacksMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() { s.callbacksMu.Lock(); delete(s.callbacks, id); s.callbacksMu.Unlock() })
	}
}

func (s *inventorySubscriptions) notifyInventory() {
	s.callbacksMu.Lock()
	callbacks := make([]func(), 0, len(s.callbacks))
	for _, callback := range s.callbacks {
		if callback != nil {
			callbacks = append(callbacks, callback)
		}
	}
	s.callbacksMu.Unlock()
	for _, callback := range callbacks {
		callback()
	}
}
