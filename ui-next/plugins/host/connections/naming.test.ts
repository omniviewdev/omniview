import { afterEach, describe, expect, it } from 'vitest';
import { checkInvariants, createTabsStore, pressedAt, movedOn } from '../../../shell/core/tabs';
import { acme } from '../../testing';
import { createContributions, type PluginChoice } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { draftPageOf } from '../pages/draftPageOf';
import type { PluginEntry } from '../../loader/pluginStore';
import { Published } from '../context/published';
import { nameTabs } from './naming';
import {
  dropConnectionDrafts,
  dropDrafts,
  keepDraft,
  keptDraft,
} from '../../../shell/core/keptDrafts';

const ENTRIES: readonly PluginEntry[] = [
  { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() },
];
const at = (contribution: string, connection?: string) => ({
  route: { plugin: 'acme', contribution, params: connection === undefined ? {} : { connection } },
});

function scene() {
  let choice: PluginChoice = { state: 'unread', keys: [], last: undefined };
  let changed = (): void => undefined;
  const plugins: PluginSource = { getSnapshot: () => ENTRIES, subscribe: () => () => undefined };
  // A window that came back with tabs that name none: they are restored before any list.
  const contributions = createContributions({
    plugins,
    frames: new Published(),
    choice: () => choice,
  });
  const tabs = createTabsStore({
    contributions: {
      ...contributions,
      complete: (route, context) =>
        choice.state === 'unread' ? route : contributions.complete?.(route, context),
    },
  });
  nameTabs(
    tabs,
    plugins,
    () => choice,
    {
      subscribe: (listener) => {
        changed = listener;
      },
    },
    (tab) => draftPageOf(ENTRIES, tab),
  );
  return {
    tabs,
    page: (id: string) => draftPageOf(ENTRIES, tabs.getSnapshot().tabs[id]),
    list: (...keys: readonly string[]) => {
      choice = { state: 'ready', keys, last: undefined };
      changed();
    },
  };
}

describe('nameTabs', () => {
  it('leaves what was typed where it was: under the same page before and after, and when the tab is there again, and under no page of another connection', () => {
    const s = scene();
    s.tabs.open(at('widgets'), { how: 'new' });
    const id = s.tabs.getSnapshot().active!;
    const typed = s.page(id);
    const pressed = pressedAt(s.tabs.getSnapshot());
    s.list('north');
    expect(s.page(id)).toBe(typed);
    // A press that waited for the list finds its person where they were.
    expect(movedOn(s.tabs.getSnapshot(), pressed)).toBe(false);
    expect(checkInvariants(s.tabs.getSnapshot())).toEqual([]);

    s.tabs.navigate(id, at('gadgets', 'north'));
    s.tabs.navigate(id, at('widgets', 'north'));
    expect(s.page(id)).toBe(typed);
    s.tabs.navigate(id, at('widgets', 'south'));
    expect(s.page(id)).toBe(typed);
    expect(s.page(s.tabs.getSnapshot().active!)).not.toBe(typed);
  });

  it('names a tab once: another list does not move it, and a list that says nothing new changes nothing', () => {
    const s = scene();
    s.tabs.open(at('widgets'), { how: 'new' });
    s.list('north');
    const named = s.tabs.getSnapshot();
    s.list('north');
    s.list('south');
    expect(s.tabs.getSnapshot()).toBe(named);
  });

  const type = (s: ReturnType<typeof scene>, tab: string, page = s.page(tab)) => {
    keepDraft(tab, {
      plugin: 'acme',
      owner: 'acme',
      offer: undefined,
      tab,
      page,
      connection: undefined,
      text: '"typed"',
      value: 'typed',
      by: new AbortController().signal,
      name: 'Note',
      writer: 'w',
    });
  };

  afterEach(() => {
    dropDrafts(() => true);
  });

  it('gives what was typed before to the connection too: it goes when that one is removed or moved, and with no other', () => {
    const s = scene();
    s.tabs.open(at('widgets'), { how: 'new' });
    const id = s.tabs.getSnapshot().active!;
    type(s, id);
    // One on a page of the tab that is read in no connection stays nobody's.
    type(s, 'other', 'the landing');
    s.list('north');
    expect(keptDraft(id)?.connection).toBe('north');
    expect(keptDraft('other')?.connection).toBeUndefined();

    // A removal and a move both let go of what was typed for the connection.
    dropConnectionDrafts('acme', 'south');
    expect(keptDraft(id)?.value).toBe('typed');
    dropConnectionDrafts('acme', 'north');
    expect(keptDraft(id)).toBeUndefined();
    expect(keptDraft('other')?.value).toBe('typed');
  });

  it('names a closed tab with the open ones: it comes back where it was, whatever the plugin has by then', () => {
    const s = scene();
    s.tabs.open(at('widgets'), { how: 'new' });
    const id = s.tabs.getSnapshot().active!;
    s.tabs.navigate(id, at('gadgets'));
    s.tabs.close(id);
    s.list('north');
    s.list('south');
    s.tabs.reopen();
    const tab = s.tabs.getSnapshot().tabs[id];
    expect(tab.location.route).toMatchObject(at('gadgets', 'north').route);
    expect(tab.history.entries).toEqual([
      at('widgets', 'north').route,
      at('gadgets', 'north').route,
    ]);
    expect(checkInvariants(s.tabs.getSnapshot())).toEqual([]);
  });

  it('leaves a tab that had two to choose from to the person, also when one is left', () => {
    const s = scene();
    s.tabs.open(at('widgets'), { how: 'new' });
    const id = s.tabs.getSnapshot().active!;
    s.list('north', 'south');
    s.list('south');
    expect(s.tabs.getSnapshot().tabs[id].location.route).toEqual(at('widgets').route);
    s.tabs.close(id);
    s.tabs.reopen();
    expect(s.tabs.getSnapshot().tabs[id].location.route).toEqual(at('widgets').route);
  });
});
