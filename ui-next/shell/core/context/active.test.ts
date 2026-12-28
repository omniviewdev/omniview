import { describe, expect, it } from 'vitest';
import { checkInvariants } from '../tabs';
import { boot, cloudPage, stackPage } from '../tabs/testing';
import { activePageOf } from './active';
import { activePageIn, activePlaceIn } from './activeIn';

// The one reader of the tab on screen. It answers the same object while the tab, its visit and its location are the same objects, so a reader that holds the answer is told nothing by a change it does not read.

describe('activePageOf', () => {
  it('is none for an empty strip and for a strip with no tab on screen', () => {
    const h = boot({ home: false });
    expect(h.state().active).toBeNull();
    expect(activePageOf(h.state())).toBeUndefined();
  });

  it('is the tab on screen, its visit, its location and the tab itself', () => {
    const h = boot();
    const id = h.open(cloudPage('instances', { item: 'i-1' }), { how: 'new' });
    const page = activePageOf(h.state());

    expect(page?.tabId).toBe(id);
    expect(page?.visit).toBe(h.state().activeVisit);
    expect(page?.location).toBe(h.state().tabs[id]?.location);
    expect(page?.tab).toBe(h.state().tabs[id]);
    expect(Object.isFrozen(page)).toBe(true);
  });

  it('keeps its object across a change of another tab, a title change of another tab and a reorder', () => {
    const h = boot();
    const [a, b, c] = h.openAll(['instances', 'volumes', 'buckets']);
    h.store.activate(b ?? '');
    const first = activePageOf(h.state());
    expect(first?.tabId).toBe(b);

    // Another tab gets a new title and a new route.
    h.store.navigate(a ?? '', cloudPage('instances', { item: 'i-9' }));
    const afterOther = activePageOf(h.state(), first);
    expect(h.state().tabs[a ?? '']?.face.title).not.toBe('Instances');
    expect(afterOther).toBe(first);

    // Another tab is marked as unsaved: its flags change, not ours.
    h.store.setUnsaved(c ?? '', true);
    expect(activePageOf(h.state(), first)).toBe(first);

    // The strip is reordered.
    h.store.reorder(c ?? '', 0);
    expect(h.ids()[0]).toBe(c);
    expect(activePageOf(h.state(), first)).toBe(first);
    expect(checkInvariants(h.state())).toEqual([]);
  });

  it('is a new object for a switch and back (a new visit), for navigation, and for a change of its own tab', () => {
    const h = boot();
    const [a, b] = h.openAll(['instances', 'volumes']);
    h.store.activate(a ?? '');
    const first = activePageOf(h.state());

    h.store.activate(b ?? '');
    const away = activePageOf(h.state(), first);
    expect(away).not.toBe(first);
    expect(away?.tabId).toBe(b);

    h.store.activate(a ?? '');
    const back = activePageOf(h.state(), away);
    expect(back?.tabId).toBe(first?.tabId);
    expect(back?.visit).not.toBe(first?.visit);
    expect(back).not.toBe(first);

    h.store.navigate(a ?? '', stackPage('services'));
    const moved = activePageOf(h.state(), back);
    expect(moved).not.toBe(back);
    expect(moved?.location).not.toBe(back?.location);

    h.store.setUnsaved(a ?? '', true);
    const unsaved = activePageOf(h.state(), moved);
    expect(unsaved).not.toBe(moved);
    expect(unsaved?.tab.flags.unsaved).toBe(true);
    expect(unsaved?.visit).toBe(moved?.visit);
  });

  it('answers what the state says whatever `before` it is given, and drops a `before` that is not the page on screen', () => {
    const h = boot();
    const [a, b] = h.openAll(['instances', 'volumes']);
    h.store.activate(a ?? '');
    const first = activePageOf(h.state());
    h.store.activate(b ?? '');
    const second = activePageOf(h.state(), first);

    expect(second?.tabId).toBe(b);
    expect(activePageOf(h.state(), first)).toEqual(second);
    h.store.close(b ?? '');
    h.store.close(a ?? '');
    expect(activePageOf(h.state(), second)?.tabId).not.toBe(b);
  });

  it('is none after the last tab is closed, whatever it is given', () => {
    const h = boot({ home: false });
    const only = h.open(cloudPage('instances'));
    const before = activePageOf(h.state());
    h.store.close(only);
    expect(h.state().active).toBeNull();
    expect(activePageOf(h.state(), before)).toBeUndefined();
  });
});

// The window's readers ask the tab model's store, never a state of their own making, so that the window works the page on screen out once for a state however many readers ask: the palette, the notices, the warm-up, the window's own frame, the
// chrome facts and the right region.

describe('activePageIn', () => {
  it("answers what activePageOf answers for the store's state, and the same object to every reader of one state", () => {
    const h = boot();
    const id = h.open(cloudPage('instances', { item: 'i-1' }), { how: 'new' });

    const first = activePageIn(h.store);
    expect(first).toEqual(activePageOf(h.state()));
    expect(first?.tabId).toBe(id);
    expect(activePageIn(h.store)).toBe(first);
    // A reader that holds a state it was told of gets that state's answer, and so does the reader that asks for it with the store's own state.
    expect(activePageIn(h.store, h.state())).toBe(first);
  });

  it('keeps its object across a change of another tab, and is a new one for a switch, a navigation and a change of its own tab', () => {
    const h = boot();
    const [a, b] = h.openAll(['instances', 'volumes']);
    h.store.activate(a ?? '');
    const first = activePageIn(h.store);

    h.store.setUnsaved(b ?? '', true);
    h.store.navigate(b ?? '', cloudPage('volumes', { item: 'v-9' }));
    expect(activePageIn(h.store)).toBe(first);

    h.store.activate(b ?? '');
    const switched = activePageIn(h.store);
    expect(switched).not.toBe(first);
    expect(switched?.tabId).toBe(b);

    h.store.setUnsaved(b ?? '', false);
    h.store.navigate(b ?? '', stackPage('services'));
    const moved = activePageIn(h.store);
    expect(moved).not.toBe(switched);
    expect(moved?.location).toBe(h.state().tabs[b ?? '']?.location);
  });

  it('keeps nothing between two stores', () => {
    const one = boot();
    const two = boot();
    one.open(cloudPage('instances'), { how: 'new' });
    two.open(cloudPage('volumes'), { how: 'new' });

    expect(activePageIn(one.store)?.tabId).toBe(one.active());
    expect(activePageIn(two.store)?.tabId).toBe(two.active());
    expect(activePageIn(one.store)).not.toBe(activePageIn(two.store));
    expect(activePageIn(one.store)?.location).toBe(one.state().tabs[one.current()]?.location);
  });

  it("is one answer for the store and for a wrapper of it that shares its snapshot, as the window's strip for the person is", () => {
    const h = boot();
    h.open(cloudPage('instances'), { how: 'new' });
    const wrapper = { ...h.store, close: () => undefined };

    expect(activePageIn(wrapper)).toBe(activePageIn(h.store));
    h.open(cloudPage('volumes'), { how: 'new' });
    expect(activePageIn(h.store)).toBe(activePageIn(wrapper));
    expect(activePlaceIn(wrapper)).toBe(activePlaceIn(h.store));
  });

  it('is none for a strip with no tab on screen', () => {
    const h = boot({ home: false });
    expect(activePageIn(h.store)).toBeUndefined();
  });
});

describe('activePlaceIn', () => {
  it('is the tab on screen, its visit and its location, and the same object until one of them changes', () => {
    const h = boot();
    const [a, b] = h.openAll(['instances', 'volumes']);
    h.store.activate(a ?? '');
    const first = activePlaceIn(h.store);

    expect(first).toEqual({
      tabId: a,
      visit: h.state().activeVisit,
      location: h.state().tabs[a ?? '']?.location,
    });

    // Nothing of the tab on screen changes with another tab's page, and nothing the place holds changes with the tab's own title or flag.
    h.store.navigate(b ?? '', cloudPage('volumes', { item: 'v-9' }));
    h.store.setUnsaved(a ?? '', true);
    expect(activePlaceIn(h.store)).toBe(first);

    h.store.activate(b ?? '');
    const away = activePlaceIn(h.store);
    expect(away).not.toBe(first);
    expect(away?.tabId).toBe(b);

    h.store.activate(a ?? '');
    const back = activePlaceIn(h.store);
    expect(back?.tabId).toBe(a);
    expect(back?.visit).not.toBe(first?.visit);

    h.store.setUnsaved(a ?? '', false);
    h.store.navigate(a ?? '', stackPage('services'));
    expect(activePlaceIn(h.store)).not.toBe(back);
  });

  it('says no tab and the visit the model is at while none is on screen', () => {
    const h = boot({ home: false });
    const only = h.open(cloudPage('instances'));
    h.store.close(only);

    expect(activePlaceIn(h.store)).toEqual({
      tabId: null,
      visit: h.state().activeVisit,
      location: undefined,
    });
    expect(activePlaceIn(h.store)).toBe(activePlaceIn(h.store));
  });
});
