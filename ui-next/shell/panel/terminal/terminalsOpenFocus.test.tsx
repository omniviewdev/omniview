import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { createPanelStore, HOST } from '../../core/panel';
import type { ShellRegistration } from '../../registration';
import { StaticShell } from '../../testing';
import { staticPanel } from '../testing';
import { hidePanel, showPanel } from '../focus';
import { createTerminals } from './terminals';
import { fakeEngineLoader, fakeTerminalFeed, type FakeEngineLoader } from './testing';
import { TERMINAL_TOOL } from './tool';

// The keyboard when a terminal opens (ch16 S116), against the REAL markup of the shell's panel and the REAL registry: `TerminalBody` takes the ask of `./bodyFocus.ts` and puts the keys through the
// emulator's own `focus`, which the fake engine counts. The page is where the keys were before, and what is not an ask (a terminal that arrives by itself, a session the model chooses) has to leave
// them there.

const registration: ShellRegistration = { plugin: { name: 'Acme' } };

const originalHeight = window.innerHeight;

/** What listens to a panel store, to stop when the test is over. */
const stops: Array<() => void> = [];

beforeEach(() => {
  window.innerHeight = 900;
});

afterEach(() => {
  cleanup();
  for (const stop of stops.splice(0)) {
    stop();
  }

  window.innerHeight = originalHeight;
});

/** The shell with its panel over the real model, the real registry and the real emulator loader; `open` is whether the panel starts open. */
function mount(options: { readonly open?: boolean } = {}) {
  const base = createPanelStore();
  const loader = fakeEngineLoader();
  const terminals = createTerminals(base, { load: loader.load });
  stops.push(terminals.sessions.attach());
  const panel = staticPanel({
    store: terminals.store,
    tools: [TERMINAL_TOOL],
    renderBody: terminals.bodyOf,
    open: options.open === true,
  });
  render(
    <StaticShell registration={registration} panel={panel}>
      <button type="button">Inside the page</button>
      <input type="search" aria-label="Type in the page" />
    </StaticShell>,
  );
  /** Makes a terminal at its prompt: `focus` is whether a press is behind it (the command, the `+`) or not (it arrived by itself). */
  const make = (title: string, focus = false): string => {
    let id = '';
    act(() => {
      id =
        terminals.sessions.open(
          {
            plugin: HOST,
            id: title,
            title,
            open: () => fakeTerminalFeed({ busy: async () => Promise.resolve({ state: 'idle' }) }),
          },
          focus ? { focus: true } : {},
        )?.id ?? '';
    });

    return id;
  };

  return { base, loader, make, terminals, user: userEvent.setup() };
}

/** How many times the emulators so far were given the keyboard. */
const taken = (loader: FakeEngineLoader): number =>
  loader.engines.reduce((total, engine) => total + engine.focuses(), 0);

const tab = (name: string): HTMLElement => screen.getByRole('tab', { name });
const inPage = () => screen.getByRole('button', { name: 'Inside the page' });
const typing = () => screen.getByRole('searchbox', { name: 'Type in the page' });

describe('the keyboard when a terminal opens', () => {
  it('goes into the emulator of a terminal opened by a press', async () => {
    const { loader, make, user } = mount({ open: true });
    await user.click(inPage());
    make('one', true);

    await waitFor(() => {
      expect(taken(loader)).toBe(1);
    });
  });

  it('goes into the emulator on screen when the panel opens (the chord)', async () => {
    const { base, loader, make, terminals, user } = mount();
    make('one');
    act(() => {
      hidePanel(terminals.store);
    });

    await user.click(inPage());
    act(() => {
      showPanel(base);
    });

    await waitFor(() => {
      expect(taken(loader)).toBe(1);
    });
  });

  it('goes into the emulator of the session whose tab is clicked', async () => {
    const { loader, make, user } = mount({ open: true });
    const one = make('one');
    const two = make('two');
    await user.click(inPage());
    await user.click(tab('one'));

    await waitFor(() => {
      expect(taken(loader)).toBeGreaterThan(0);
    });

    expect(one).not.toBe(two);
    expect(tab('one')).toHaveAttribute('aria-selected', 'true');
  });

  it.each(['page', 'panel'])(
    'does not take keys back after a move to another %s control while connecting',
    async (where) => {
      const { terminals, loader } = mount({ open: true });
      const feed = fakeTerminalFeed({ state: 'starting' });
      act(() => {
        terminals.sessions.open(
          { plugin: HOST, id: 'slow', title: 'slow', open: () => feed },
          { focus: true },
        );
      });
      await waitFor(() => {
        expect(loader.engines).toHaveLength(1);
      });
      const destination =
        where === 'page' ? inPage() : screen.getByRole('button', { name: 'Hide panel' });
      act(() => {
        destination.focus();
      });
      await act(async () => {
        feed.set({ state: 'running' });
        await Promise.resolve();
      });
      expect(destination).toHaveFocus();
      expect(taken(loader)).toBe(0);
    },
  );

  it('is not taken by a terminal that arrives with no press behind it, nor by the model showing the panel', async () => {
    const { base, loader, make, user } = mount({ open: true });
    await user.click(typing());
    make('one');

    await act(async () => {
      await Promise.resolve();
    });

    expect(taken(loader)).toBe(0);
    expect(tab('one')).toBeInTheDocument();
    act(() => {
      // The panel is put on screen by the model (a page that shows the tool, a restored window): no press asked for the keyboard, so the field keeps it.
      base.hide();
      base.show();
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(taken(loader)).toBe(0);
    expect(typing()).toHaveFocus();
  });
});
