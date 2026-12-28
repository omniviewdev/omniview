import { describe, expect, it } from 'vitest';
import { createSelectors, restorePanel, serialise } from './index';
import { boot, session, tool } from './testing';

// What a session is about, for its glyph (the visual engine's surfaces): set when it opens from the target's resource, kept in the saved panel, and part of what a tab draws. A subject that is not valid costs the session its
// badge and nothing else.

const SUBJECT = { visual: 'res:acme/north/item-a', type: 'type:acme/acme:/items', fallback: 'box' };
const open = () => boot({ hostTools: [tool('logs', 'Logs', 20)], plugins: { acme: [] } });

describe('a session with a subject', () => {
  it('keeps it, normalised, and says it on its tab', () => {
    const h = open();
    h.store.openSession(
      session('logs', 'acme', 'worker', { subject: { ...SUBJECT, fallback: ' box ' } }),
    );
    expect(h.snapshot().sessions.s1?.subject).toEqual(SUBJECT);
    expect(createSelectors().sessionItem(h.snapshot(), 's1')?.subject).toEqual(SUBJECT);
  });

  it('opens without the badge when the subject is not valid, and is a session all the same', () => {
    const h = open();
    const opened = h.store.openSession(
      session('logs', 'acme', 'worker', { subject: { visual: 'a\nb' } }),
    );
    expect(opened.status).toBe('done');
    expect(h.snapshot().sessions.s1).not.toHaveProperty('subject');
  });

  it('is saved with the session and read back with it, in a session that is ended', () => {
    const h = open();
    h.store.openSession(session('logs', 'acme', 'worker', { subject: SUBJECT }));
    const text = JSON.stringify(serialise(h.snapshot()));
    const restored = restorePanel(JSON.parse(text) as unknown, { now: 5_000_000 });
    expect(restored.ok && restored.state.sessions.s1?.subject).toEqual(SUBJECT);
    expect(restored.ok && restored.state.sessions.s1?.state).toBe('ended');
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
          subject: { visual: 42, type: 'x\u0000y' },
        },
      ],
    };
    const restored = restorePanel(doc, { now: 5_000_000 });
    expect(restored.ok).toBe(true);
    if (restored.ok) {
      expect(restored.state.sessions.s1).not.toHaveProperty('subject');
      expect(restored.repaired).toBe(true);
      expect(restored.problems.join(' ')).toContain('subject');
    }
  });

  it("keeps a tab's item, and the subject in it, while nothing the tab draws changed: another session changing does not render this one", () => {
    const h = open();
    h.store.openSession(session('logs', 'acme', 'worker', { subject: SUBJECT }));
    h.store.openSession(session('logs', 'acme', 'other'));
    const selectors = createSelectors();
    const before = selectors.sessionItem(h.snapshot(), 's1');
    h.store.setSessionState('s2', { state: 'running' });
    expect(selectors.sessionItem(h.snapshot(), 's1')).toBe(before);
    expect(before?.subject).toBe(h.snapshot().sessions.s1?.subject);
  });
});
