package resource

import "sync"

// An arm of the data plane that is not a source session keeps views of its own, and tells their windows through the delivery that the source views are told through. The delivery asks the
// coordinator, which owns it, to build again the views of a window that missed what they made; and the realm tells the coordinator that a window is gone. The arms that keep views of their own
// join here, so that both reach them as they reach the source views: the coordinator knows nobody's name but this list.

// viewOwnerHooks is what an arm asks to be told of an owner: that its window is gone, which views it has now, with what closes each (the page of its window is over, and the owner opens others), that it missed what the arm's views made, and that what the budget of the window says of the views changed
// (it is over its budget, or it is not). Each may be nil.
type viewOwnerHooks struct {
	retire   func(owner string)
	viewsOf  func(owner string) []func()
	resync   func(owner string)
	announce func(owner string)
	// connections is told that how some connection stands may have changed. It waits for nothing.
	connections func()
}

// viewOwners is the arms that joined, in the order they joined.
type viewOwners struct {
	mu    sync.Mutex
	hooks []viewOwnerHooks
}

// joinViewOwners adds an arm to those that are told of an owner. Native composition only: the arm is built with the controller, before any window opens a view.
func (c *controller) joinViewOwners(hooks viewOwnerHooks) {
	c.viewOwners.mu.Lock()
	defer c.viewOwners.mu.Unlock()
	c.viewOwners.hooks = append(c.viewOwners.hooks, hooks)
}

// joinedViewOwners lists the arms that joined. The hooks are called with no lock held: an arm closes its views, which wait for their windows.
func (c *controller) joinedViewOwners() []viewOwnerHooks {
	c.viewOwners.mu.Lock()
	defer c.viewOwners.mu.Unlock()
	return append([]viewOwnerHooks(nil), c.viewOwners.hooks...)
}

// retireViewOwners tells the arms that the window of an owner is gone.
func (c *controller) retireViewOwners(owner string) {
	for _, hooks := range c.joinedViewOwners() {
		if hooks.retire != nil {
			hooks.retire(owner)
		}
	}
}

// viewsOfOwner is what closes each view that the arms hold for an owner now.
func (c *controller) viewsOfOwner(owner string) []func() {
	var closes []func()
	for _, hooks := range c.joinedViewOwners() {
		if hooks.viewsOf != nil {
			closes = append(closes, hooks.viewsOf(owner)...)
		}
	}
	return closes
}

// announceViewOwners tells the arms that what the budget of the window of an owner says of their views changed.
func (c *controller) announceViewOwners(owner string) {
	for _, hooks := range c.joinedViewOwners() {
		if hooks.announce != nil {
			hooks.announce(owner)
		}
	}
}

// resyncViewOwners tells the arms that the window of an owner missed what their views made.
func (c *controller) resyncViewOwners(owner string) {
	for _, hooks := range c.joinedViewOwners() {
		if hooks.resync != nil {
			hooks.resync(owner)
		}
	}
}

// connectionsChanged tells the arms that how some connection stands may have changed. It may be called under the locks of the controller: a hook only notes it.
func (o *viewOwners) connectionsChanged() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, hooks := range o.hooks {
		if hooks.connections != nil {
			hooks.connections()
		}
	}
}
