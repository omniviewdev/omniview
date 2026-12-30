import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { useEffect, useMemo, useRef, useSyncExternalStore } from 'react';
import type { PanelStore, Session, ToolInput } from '../core/panel';
import type { ShellRegistration } from '../registration';
import { StaticShell } from '../testing';
import {
  askBodyFocus,
  bodyFocusGeneration,
  keyboardOfBody,
  pendingBodyFocus,
  subscribeBodyFocus,
  takeBodyFocus,
} from './bodyFocus';
import { hidePanel, showPanel } from './focus';
import { staticPanel, type StaticPanelOptions, type StaticSession } from './testing';

// Where the keyboard goes when a session's body comes on screen (ch16 S116, S116a), over the REAL panel markup and the REAL strips: `bodyFocus.ts` finds a body by the slot the panel draws and takes what
// the body marks as its keyboard, so a test over markup of its own could pass while the shell draws something else. The bodies here are invented — the emulator's input is the Terminal body's own rule,
// the log list the Logs body's: what is under test is the ask, who makes it, who may serve it, what is not an ask, and when an ask is let go.

const registration: ShellRegistration = { plugin: { name: 'Acme' } };
const TERMINAL: ToolInput = { id: 'terminal', label: 'Terminal', icon: 'terminal', order: 10 };
const LOGS: ToolInput = { id: 'logs', label: 'Logs', icon: 'file-text', order: 20 };

/** The session whose body marks its own keyboard: the panel takes what a body marks, and its first control when it marks nothing. */
const MARKED = 'zsh';

/** The session whose body serves its own keyboard, as the emulator does: the panel will not reach into it, so only the body itself takes the keys. */
const SELF = 'own-shell';

const originalHeight = window.innerHeight;

beforeEach(() => {
  window.innerHeight = 900;
});

afterEach(() => {
  cleanup();
  window.innerHeight = originalHeight;
});

type FixtureProps = {
  readonly store: PanelStore;
  readonly session: Session;
  readonly visible: boolean;
};

/**
 * A body that serves its own keyboard, as `LogsBody` does: on the commit that shows it, it takes the ask for its session and puts the keys where its own keyboard is. A body that takes them through
 * another API (the emulator, in `TerminalBody`) has its own rule and is the Terminal tool's test.
 */
function FixtureBody({ store, session, visible }: FixtureProps) {
  const root = useRef<HTMLDivElement>(null);
  // A body that took its keys through its own API (the emulator) has nothing else to wake it when a press asks for them after it is drawn, so it watches the panel's asks: `TerminalBody` does this through `sessions.subscribeKeyboard`.
  const subscribe = useMemo(
    () => (onChange: () => void) => subscribeBodyFocus(store, onChange),
    [store],
  );
  const asked = useSyncExternalStore(subscribe, () => bodyFocusGeneration(store));
  useEffect(() => {
    const element = root.current;
    if (visible && element !== null && takeBodyFocus(store, session.id)) {
      keyboardOfBody(element)?.focus();
    }
  }, [store, session.id, visible, asked]);

  return (
    <div
      ref={root}
      data-fixture="body"
      data-session={session.title}
      data-visible={visible ? 'true' : 'false'}
      {...(session.title === SELF ? { 'data-shell-keyboard': 'own' } : {})}
    >
      <button
        type="button"
        {...(session.title === MARKED ? { 'data-shell-focus': '' } : {})}
      >{`Work in ${session.title}`}</button>
      <button type="button">{`Elsewhere in ${session.title}`}</button>
    </div>
  );
}

function mount(options: StaticPanelOptions = {}) {
  const panel = staticPanel({ tools: [TERMINAL, LOGS], ...options });
  const bindings = {
    ...panel,
    renderBody: (session: Session, visible: boolean) => (
      <FixtureBody store={panel.store} session={session} visible={visible} />
    ),
  };
  render(
    <StaticShell registration={registration} panel={bindings}>
      <button type="button">Inside the page</button>
      <input type="search" aria-label="Type in the page" />
    </StaticShell>,
  );
  return { panel, store: panel.store, user: userEvent.setup() };
}

const zsh = (): StaticSession => ({ tool: 'terminal', title: MARKED, state: 'running' });
const fish = (): StaticSession => ({ tool: 'terminal', title: 'fish', state: 'running' });
const worker = (): StaticSession => ({ tool: 'logs', title: 'worker/app', state: 'running' });
const three = (): StaticSession[] => [zsh(), fish(), worker()];

const inPage = () => screen.getByRole('button', { name: 'Inside the page' });
const typing = () => screen.getByRole('searchbox', { name: 'Type in the page' });
const tab = (name: string): HTMLElement => screen.getByRole('tab', { name });
/** A body's keyboard control, whether its slot is on screen or not: a hidden slot is still in the document, and takes no focus. */
const work = (title: string): HTMLElement =>
  screen.getByRole('button', { name: `Work in ${title}`, hidden: true });
const elsewhere = (title: string): HTMLElement =>
  screen.getByRole('button', { name: `Elsewhere in ${title}`, hidden: true });

const idOf = (store: PanelStore, title: string): string => {
  const found = Object.values(store.getSnapshot().sessions).find((one) => one.title === title);
  if (found === undefined) {
    throw new Error(`the panel has no session titled ${title}`);
  }

  return found.id;
};

describe('the keyboard when a body comes on screen', () => {
  it('goes into a body that is drawn already when a press asks for its keys again', async () => {
    const { store, user } = mount({
      open: true,
      sessions: [{ tool: 'terminal', title: SELF, state: 'running' }, zsh()],
    });
    const ownId = idOf(store, SELF);

    // The panel will not reach into a body that serves its own keyboard: an ask is served by the body, and a body that is drawn already is woken by the ask alone.
    act(() => {
      askBodyFocus(store, ownId);
    });

    await waitFor(() => {
      expect(work(SELF)).toHaveFocus();
    });

    // The keyboard goes to a control of the page that is not being typed in, and a press asks for this body again: the model changes nothing about it, and nothing else is waiting — the ask alone must wake it.
    await user.click(inPage());
    expect(work(SELF)).not.toHaveFocus();
    act(() => {
      askBodyFocus(store, ownId);
    });

    await waitFor(() => {
      expect(work(SELF)).toHaveFocus();
    });

    expect(pendingBodyFocus(store, ownId)).toBe(false);
  });

  it('is retired by the choice made after it: a body that was not drawn when it was asked for cannot take the keys back later', async () => {
    const { store, user } = mount({ sessions: three() });
    const workerId = idOf(store, 'worker/app');
    await user.click(inPage());

    // The logs session is asked for while the panel is closed: its body is not drawn, so the ask waits.
    act(() => {
      askBodyFocus(store, workerId);
    });

    // The panel opens on its own tool, and that body takes the keys: the ask that is still waiting for the logs body is retired, because the newest press wins.
    act(() => {
      showPanel(store);
    });

    await waitFor(() => {
      expect(work(MARKED)).toHaveFocus();
    });

    // The logs body comes on screen by the model, with no press behind it: it serves nothing, and the terminal keeps the keyboard.
    act(() => {
      store.revealSession(workerId);
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(takeBodyFocus(store, workerId)).toBe(false);
    expect(work(MARKED)).toHaveFocus();
    expect(pendingBodyFocus(store, workerId)).toBe(false);
  });

  it('goes into the body of the session on screen when the panel opens, and not onto the tool tab', async () => {
    const { store, user } = mount({ sessions: three() });
    await user.click(inPage());
    act(() => {
      showPanel(store);
    });

    await waitFor(() => {
      expect(work(MARKED)).toHaveFocus();
    });

    expect(tab('Terminal')).not.toHaveFocus();
  });

  it('goes into the session of a tool whose tab is clicked, taking what its body marks and, when it marks nothing, its first control', async () => {
    const { user } = mount({ open: true, sessions: three() });
    await user.click(tab('Logs'));
    await waitFor(() => {
      expect(work('worker/app')).toHaveFocus();
    });

    await user.click(tab('Terminal'));
    await waitFor(() => {
      expect(work(MARKED)).toHaveFocus();
    });

    expect(elsewhere(MARKED)).not.toHaveFocus();
  });

  it("goes into a session's body when its tab is clicked", async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(tab(MARKED));
    await waitFor(() => {
      expect(work(MARKED)).toHaveFocus();
    });

    await user.click(tab('fish'));
    await waitFor(() => {
      expect(work('fish')).toHaveFocus();
    });

    expect(store.getSnapshot().active.terminal).toBe(idOf(store, 'fish'));
  });

  it('takes the keyboard from page search when the panel chord explicitly opens a session', async () => {
    const { user } = mount({ sessions: three() });
    await user.click(typing());
    await user.keyboard('{Control>}j{/Control}');
    await waitFor(() => expect(work(MARKED)).toHaveFocus());
  });

  it('lets arrows browse the strip, then gives Enter to the chosen body', async () => {
    const { user } = mount({ open: true, sessions: three() });
    act(() => {
      tab(MARKED).focus();
    });
    await user.keyboard('{ArrowRight}');
    expect(tab('fish')).toHaveFocus();
    expect(tab(MARKED)).toHaveAttribute('aria-selected', 'true');
    await user.keyboard('{Enter}');
    expect(work('fish')).toHaveFocus();
  });

  it('does not replay a queued opening after the panel has already closed', async () => {
    const { store, user } = mount({ sessions: three() });
    await user.click(inPage());
    await act(async () => {
      showPanel(store);
      hidePanel(store);
      await Promise.resolve();
    });
    expect(inPage()).toHaveFocus();
    expect(pendingBodyFocus(store)).toBe(false);
  });

  it('keeps the new focus when a panel close and a page choice share one turn', async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(tab(MARKED));
    await act(async () => {
      hidePanel(store);
      typing().focus();
      await Promise.resolve();
    });
    expect(typing()).toHaveFocus();
  });

  it('is asked for by one press only: a body drawn again does not take the keyboard back', async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(tab('fish'));
    await waitFor(() => {
      expect(work('fish')).toHaveFocus();
    });

    const control = elsewhere('fish');
    await user.click(control);
    expect(control).toHaveFocus();

    // The other tool comes on screen and goes again, and the session is chosen by the model with no press behind it: the body of `fish` is drawn, with nobody asking for its keys.
    await user.click(tab('Logs'));
    await waitFor(() => {
      expect(work('worker/app')).toHaveFocus();
    });

    act(() => {
      store.activateSession(idOf(store, 'fish'));
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(store.getSnapshot().active.terminal).toBe(idOf(store, 'fish'));
    expect(pendingBodyFocus(store)).toBe(false);
  });
});

describe('what is not an ask', () => {
  it('a panel that comes back open with a session leaves the keyboard on the page (A23)', async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(inPage());

    expect(work(MARKED)).not.toHaveFocus();
    expect(pendingBodyFocus(store)).toBe(false);
  });

  it('leaves the keyboard with a field the person is typing in, and waits with its ask', async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(typing());
    await user.keyboard('po');
    act(() => {
      askBodyFocus(store, idOf(store, MARKED));
    });

    expect(typing()).toHaveFocus();
    expect(pendingBodyFocus(store, idOf(store, MARKED))).toBe(true);
  });

  it('lets go of an ask that was waiting when the panel hides, so nothing is taken when it opens again', async () => {
    const { store, user } = mount({ open: true, sessions: three() });
    await user.click(typing());
    act(() => {
      askBodyFocus(store, idOf(store, MARKED));
    });

    expect(pendingBodyFocus(store, idOf(store, MARKED))).toBe(true);
    act(() => {
      hidePanel(store);
    });

    expect(pendingBodyFocus(store)).toBe(false);

    // The panel comes back by the model alone (a session that arrives, a page that shows it): the ask the hide let go of does not fire late.
    act(() => {
      store.show();
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(work(MARKED)).not.toHaveFocus();
    expect(typing()).toHaveFocus();
  });
});
