import { MenuHost } from '@omniviewdev/kit';
import { act } from '@testing-library/react';
import { useEffect, useState } from 'react';
import { vi } from 'vitest';
import type { ChromeLayoutSnapshot, ChromeLayoutStore } from '../../../page/columnLayout';
import { makeNotices, manualClock } from '../../../shell/core/notices/testing';
import { createCentre } from '../../../shell/notices/centreControl';
import { createNoticesAnnouncer, type NoticesBindings } from '../../../shell/notices/host';
import type { PanelBindings } from '../../../shell/panel/host';
import { staticPanel } from '../../../shell/panel/testing';
import type { ShellRegistration } from '../../../shell/registration';
import { Shell } from '../../../shell/Shell';
import type { ChromeBindings } from '../../../shell/chrome/types';
import type { TabsStore } from '../../../shell/core/tabs';
import { staticTabs } from '../../../shell/testing';
import type { PluginSource } from '../../loader/pluginSource';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { startChrome } from './chrome';
import { useChromeItems } from '../../../shell/chrome/hostItems';
import { useChromeBindings } from './useChromeBindings';

// Test support only: nothing in the product imports this file. A window as the host makes it for its bars (the shell, the extension authority, the layout store, the host's items and the code that draws them), with nothing invented but the pieces a test
// has no use for: one page, no plugin, a layout store that holds nothing and a bottom panel that has nothing in it. A test puts what it wants to say as host items beside it, inside `ChromeItemsProvider`, as the entry does.

const REGISTRATION: ShellRegistration = { plugin: { name: 'Acme' } };
const PAGE = { title: 'Widgets', icon: 'box', path: ['Acme', 'north', 'Widgets'] } as const;
/** The window's plugins: none is installed. */
const NO_PLUGINS: PluginSource = { subscribe: () => () => undefined, getSnapshot: () => [] };
/** A person who arranged nothing. */
const NOTHING_ARRANGED: ChromeLayoutSnapshot = { statusBar: [], topBar: [], writable: true };
const LAYOUTS: { readonly chrome: ChromeLayoutStore } = {
  chrome: {
    subscribe: () => () => undefined,
    snapshot: () => NOTHING_ARRANGED,
    waiting: () => false,
    unreadable: () => false,
    writer: () => () => undefined,
  },
};

export type BarsProps = {
  readonly authority: ExtensionAuthority;
  /** The window has a bottom panel, and so its toggle in the status bar. Default: no. */
  readonly panel?: boolean | undefined;
};

/** What the window has besides the bars: its tabs, its notices (whose bell the status bar ends with) and its bottom panel, where a test asks for one. */
type Having = {
  readonly tabs: TabsStore;
  readonly notices: NoticesBindings;
  readonly panel: PanelBindings;
};

function windowOf(): Having {
  const announcer = createNoticesAnnouncer();
  const notices: NoticesBindings = {
    store: makeNotices({ announce: announcer.announce }, manualClock()).store,
    announcer,
    centre: createCentre(),
  };
  return { tabs: staticTabs([PAGE]), notices, panel: staticPanel() };
}

function Frame({
  having,
  chrome,
  panel,
}: {
  readonly having: Having;
  readonly chrome: ChromeBindings | undefined;
  readonly panel: boolean;
}) {
  return (
    <MenuHost>
      <Shell
        registration={REGISTRATION}
        tabs={having.tabs}
        renderPage={() => null}
        empty={null}
        chrome={chrome}
        notices={having.notices}
        panel={panel ? having.panel : undefined}
      />
    </MenuHost>
  );
}

/** The window as the host makes it: the bars draw what the gate gives them, once the window has painted and a bar has something to arrange (`useChromeBindings`). The frames are the test's (`stubFrames`, `arrive`). */
export function GatedBars({ authority, panel = false }: BarsProps) {
  const hostItems = useChromeItems();
  const [having] = useState(windowOf);
  const chrome = useChromeBindings({
    authority,
    layouts: LAYOUTS,
    hostItems,
    tabs: having.tabs,
    notices: having.notices.store,
    plugins: NO_PLUGINS,
    navigation: null,
  });
  return <Frame having={having} chrome={chrome} panel={panel} />;
}

/** The same bars, started as the window is made and not when it has painted: for a test of what an item draws and what a press on it does, and not of when the code that draws it is read. Drawn by the first render, with nothing to wait for. */
export function StartedBars({ authority, panel = false }: BarsProps) {
  const hostItems = useChromeItems()!;
  const [having] = useState(windowOf);
  // The window has no navigation, so there is none to hear change.
  const [started] = useState(() =>
    startChrome({
      authority,
      layouts: LAYOUTS,
      hostItems,
      now: () => ({
        authority,
        layouts: LAYOUTS,
        hostItems,
        tabs: having.tabs,
        notices: having.notices.store,
        plugins: NO_PLUGINS,
        navigation: null,
      }),
      navigated: () => () => undefined,
    }),
  );
  useEffect(() => started.stop, [started]);
  return <Frame having={having} chrome={started.bindings} panel={panel} />;
}

// ── the window's animation frames ─────────────────────────────────────────────

const frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;
const realTimeout = globalThis.setTimeout;
/** The running test's own signal, which Vitest aborts when its time is up. */
let testSignal: AbortSignal;

/** The window's animation frames are the test's: none runs until `arrive` says the window drew one. Call it where the test sets up, with the test's own signal (`beforeEach(({ signal }) => …)`); `vi.unstubAllGlobals()` ends it. */
export function stubFrames(signal: AbortSignal): void {
  testSignal = signal;
  frames.clear();
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    const id = nextFrame++;
    frames.set(id, callback);
    return id;
  });
  vi.stubGlobal('cancelAnimationFrame', (id: number) => {
    frames.delete(id);
  });
}

const turn = async (): Promise<void> => {
  const { promise, resolve } = Promise.withResolvers<void>();
  realTimeout(resolve, 0);
  return promise;
};

/** The window draws the frames it asked for, and the event loop turns once. */
async function step(): Promise<void> {
  await act(async () => {
    const due = [...frames.values()];
    frames.clear();
    for (const callback of due) {
      callback(performance.now());
    }

    await turn();
  });
}

/**
 * The window draws frames, and what it waits for besides is turns of the event loop, until `done`. It waits for the condition itself, however many turns that takes: no count of turns and no clock of the machine decides it. A condition that never holds is ended by the test's own
 * timeout, and the signal of the test that asked, which that timeout aborts, ends this loop too, so that it does not run the frames of the next test.
 */
export async function arrive(done: () => boolean, what: string): Promise<void> {
  const signal = testSignal;
  while (!done()) {
    if (signal.aborted) {
      throw new Error(`never: ${what}`);
    }

    await step();
  }
}

/** The window draws frames and the event loop turns, a number of times that is enough for whatever would have arrived: for a test that says nothing arrives. */
export async function pass(): Promise<void> {
  for (let i = 0; i < 10; i++) {
    await step();
  }
}
