import { describe, expect, it } from 'vitest';
import { checkInvariants } from '../tabs';
import { boot, cloudPage, stackPage } from '../tabs/testing';
import { activePageOf } from './active';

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
