import { describe, expect, it } from 'vitest';
import { NO_CONTEXT } from '../tabs/context';
import type { TabContext } from '../tabs/types';
import { createSelectors, restorePanel, serialise } from './index';
import { boot, session, tool } from './testing';

// Where a session belongs (`TabContext`, the descriptor the tabs of the top strip carry too): set when it opens from what the host's registration said, kept in the saved panel, and part of what a tab and its card draw.
// A context that is not valid costs the session that context and nothing else.

const CONTEXT = {
  plugin: { id: 'acme', name: 'Acme', icon: { glyph: 'box', tone: 'orange' as const } },
  connection: { id: 'north-57a082bd74', name: 'north', visual: 'conn:acme/north-57a082bd74' },
  resource: { kind: 'Worker', name: 'orders-api' },
};
const open = () => boot({ hostTools: [tool('logs', 'Logs', 20)], plugins: { acme: [] } });

describe('a session with a context', () => {
  it('keeps it, normalised, and says it on its tab', () => {
    const h = open();
    h.store.openSession(
      session('logs', 'acme', 'worker', {
        context: { ...CONTEXT, resource: { kind: ' Worker ', name: ' orders-api ' } },
      }),
    );
    expect(h.snapshot().sessions.s1?.context).toEqual(CONTEXT);
    expect(createSelectors().sessionItem(h.snapshot(), 's1')?.context).toEqual(CONTEXT);
  });

  it('has an empty object on its tab when the host said nothing, the same one for every such session', () => {
    const h = open();
    h.store.openSession(session('logs', 'acme', 'worker'));
    h.store.openSession(session('logs', 'acme', 'other'));
    const selectors = createSelectors();
    expect(selectors.sessionItem(h.snapshot(), 's1')?.context).toBe(NO_CONTEXT);
    expect(selectors.sessionItem(h.snapshot(), 's2')?.context).toBe(NO_CONTEXT);
    expect(h.snapshot().sessions.s1).not.toHaveProperty('context');
  });

  it('opens without it when it is not valid, and is a session all the same', () => {
    const h = open();
    const hostile: unknown = { plugin: { id: 'a\nb' }, connection: 'north' };
    const opened = h.store.openSession(
      session('logs', 'acme', 'worker', { context: hostile as TabContext }),
    );
    expect(opened.status).toBe('done');
    expect(h.snapshot().sessions.s1).not.toHaveProperty('context');
  });

  it('is saved with the session and read back with it, in a session that is ended', () => {
    const h = open();
    h.store.openSession(session('logs', 'acme', 'worker', { context: CONTEXT }));
    const text = JSON.stringify(serialise(h.snapshot()));
    const restored = restorePanel(JSON.parse(text) as unknown, { now: 5_000_000 });
    expect(restored.ok && restored.state.sessions.s1?.context).toEqual(CONTEXT);
    expect(restored.ok && restored.state.sessions.s1?.state).toBe('ended');
  });

  it('is read back as none from a panel saved before there was one: the saved document did not change shape', () => {
    const doc = {
      version: 1,
      open: false,
      height: null,
      tool: null,
      active: {},
      sessions: [{ id: 's1', tool: 'logs', plugin: 'acme', title: 'worker', scope: '' }],
    };
    const restored = restorePanel(doc, { now: 5_000_000 });
    expect(restored.ok && restored.repaired).toBe(false);
    expect(restored.ok && restored.state.sessions.s1).not.toHaveProperty('context');
  });

  it('is dropped alone when a saved one is damaged: the session is kept, and the repair is told', () => {
    const doc = {
      version: 1,
      open: false,
      height: null,
      tool: null,
      active: {},
      sessions: [
        {
          id: 's1',
          tool: 'logs',
          plugin: 'acme',
          title: 'worker',
          scope: '',
          context: { plugin: 7, connection: { name: 'north' } },
        },
      ],
    };
    const restored = restorePanel(doc, { now: 5_000_000 });
    expect(restored.ok).toBe(true);
    if (restored.ok) {
      expect(restored.state.sessions.s1).not.toHaveProperty('context');
      expect(restored.repaired).toBe(true);
      expect(restored.problems.join(' ')).toContain('context');
    }
  });

  it("keeps a tab's item, and the context in it, while nothing the tab draws changed: another session changing does not render this one", () => {
    const h = open();
    h.store.openSession(session('logs', 'acme', 'worker', { context: CONTEXT }));
    h.store.openSession(session('logs', 'acme', 'other'));
    const selectors = createSelectors();
    const before = selectors.sessionItem(h.snapshot(), 's1');
    h.store.setSessionState('s2', { state: 'running' });
    expect(selectors.sessionItem(h.snapshot(), 's1')).toBe(before);
    expect(before?.context).toBe(h.snapshot().sessions.s1?.context);
  });
});
