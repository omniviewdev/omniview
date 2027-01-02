import type { ReactNode } from 'react';
import { MenuHost } from '@omniviewdev/kit';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { unloadedFailure } from '../../plugins/loader/failure';
import { createPluginsModel, type PluginsModel } from './core/model';
import { harness, inventoryEntry, settle, type Harness } from './core/testing';
import type { InventoryEntry } from './core/types';
import { SENTENCES, undeclaredCapabilitiesSentence } from './core/words';
import { acme } from '../../plugins/testing';
import { Detail } from './Detail';
import { ExtensionFactsContext } from './extensionFacts';

/** The page without the plugin host: it says it has no extension authority. */
function Hostless({ children }: { readonly children: ReactNode }) {
  return (
    <ExtensionFactsContext.Provider value={null}>
      <MenuHost>{children}</MenuHost>
    </ExtensionFactsContext.Provider>
  );
}

// The detail pane of the Plugins page over a real model: what each state says (the chip, the lane, which slot buttons exist), that every action is the model's, the More menu, the progress that takes the primary slot and holds the
// focus, the card's rows, the empty pane, and that nothing a plugin wrote reaches the document.

type Opened = {
  readonly h: Harness;
  readonly model: PluginsModel;
  readonly onUninstall: Mock<(id: string) => void>;
};

const stops: Array<() => void> = [];
let popoverRule: HTMLStyleElement;

beforeEach(() => {
  // jsdom's default stylesheet hides every popover that is not `:popover-open`, a state it cannot match, so the menu's items could not be found by role. A browser shows the popover once it has been shown: this is the same rule, in the page
  // (the kit's own tests do the same).
  popoverRule = document.createElement('style');
  popoverRule.textContent = '[data-ov-menu-popup][popover] { display: block !important; }';
  document.head.append(popoverRule);
});

afterEach(() => {
  popoverRule.remove();
  for (const stop of stops.splice(0)) {
    stop();
  }
});

/** A model over `entries`, attached and read, and the pane for `id` rendered over it. */
async function open(
  entries: readonly InventoryEntry[],
  id: string | null = entries[0]?.id ?? null,
  onOpenPlugin?: () => void,
): Promise<Opened> {
  const h = harness(entries);
  const model = createPluginsModel(h.deps);
  stops.push(model.attach());
  await act(async () => {
    await settle();
  });
  const onUninstall = vi.fn<(id: string) => void>();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Detail
        model={model}
        source="installed"
        id={id}
        onUninstall={onUninstall}
        onOpenPlugin={onOpenPlugin}
      />
    </QueryClientProvider>,
    { wrapper: Hostless },
  );
  return { h, model, onUninstall };
}

const part = (name: string): HTMLElement | null =>
  document.querySelector<HTMLElement>(`[data-pl-part="${name}"]`);

const slotButtons = (slot: 'slot-primary' | 'slot-secondary'): string[] =>
  Array.from(part(slot)?.querySelectorAll('button') ?? [], (button) => button.textContent);

const rowLabels = (): string[] =>
  Array.from(document.querySelectorAll('[data-pl-part="card"] dt'), (term) => term.textContent);

/** Opens the More menu and answers the names of its items. */
function menuItems(): string[] {
  const trigger = part('head-more');
  if (trigger === null) {
    return [];
  }

  fireEvent.click(trigger);
  return screen.queryAllByRole('menuitem', { hidden: true }).map((item) => item.textContent);
}

describe('capabilities a plugin reports and its manifest does not declare', () => {
  it("says so on the Status tab, with the host's names, and says nothing for a plugin with none", async () => {
    await open([inventoryEntry('alpha', { undeclaredCapabilities: ['exec', 'networker'] })]);
    fireEvent.click(screen.getByRole('tab', { name: 'Status' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent(
      undeclaredCapabilitiesSentence(['exec', 'networker']),
    );
    expect(undeclaredCapabilitiesSentence(['exec', 'networker'])).toBe(
      'This plugin reports capabilities its manifest does not declare: exec, networker. They are not active.',
    );
  });

  it('says what it provides that this version does not use', async () => {
    await open([inventoryEntry('alpha', { unservedCapabilities: ['log', 'log.v2'] })]);
    fireEvent.click(screen.getByRole('tab', { name: 'Status' }));
    expect(screen.getByRole('tabpanel')).toHaveTextContent(
      'This plugin provides capabilities this version of Omniview does not use: log, log.v2. They are not active.',
    );
  });

  it('draws no notice for a plugin whose process and manifest agree', async () => {
    await open([inventoryEntry('alpha')]);
    fireEvent.click(screen.getByRole('tab', { name: 'Status' }));
    expect(screen.getByRole('tabpanel')).not.toHaveTextContent('does not declare');
  });
});

describe('each state of a plugin', () => {
  // The status lane's look: the quiet lane (no glyph) for a plugin that runs or is on its way, else a notice with the glyph of its tone.
  type Look = 'quiet' | 'status-info' | 'status-warning' | 'status-error';
  type Case = {
    readonly name: string;
    readonly entry: InventoryEntry;
    readonly chip: string | null;
    readonly title: string;
    readonly sentence: string;
    readonly tone: string;
    readonly look: Look;
    readonly primary: string[];
    readonly secondary: string[];
    readonly progress: boolean;
  };
  const cases: Case[] = [
    {
      name: 'running',
      entry: inventoryEntry('alpha'),
      chip: 'Running',
      title: 'Alpha is running',
      sentence: SENTENCES.running,
      tone: 'success',
      look: 'quiet',
      primary: [],
      secondary: ['Reload'],
      progress: false,
    },
    {
      name: 'starting',
      entry: inventoryEntry('alpha', { phase: 'Starting' }),
      chip: 'Starting',
      title: 'Starting Alpha…',
      sentence: SENTENCES.starting,
      tone: 'neutral',
      look: 'quiet',
      primary: [],
      secondary: [],
      progress: true,
    },
    {
      name: 'starting again',
      entry: inventoryEntry('alpha', { phase: 'Recovering' }),
      chip: 'Recovering',
      title: 'Starting Alpha again…',
      sentence: SENTENCES.recovering,
      tone: 'neutral',
      look: 'quiet',
      primary: [],
      secondary: [],
      progress: true,
    },
    {
      name: 'stopping',
      entry: inventoryEntry('alpha', { phase: 'Stopping' }),
      chip: 'Stopping',
      title: 'Stopping Alpha…',
      sentence: SENTENCES.stopping,
      tone: 'neutral',
      look: 'quiet',
      primary: [],
      secondary: [],
      progress: true,
    },
    {
      name: 'degraded',
      entry: inventoryEntry('alpha', { phase: 'Degraded' }),
      chip: 'Degraded',
      title: 'Alpha is running with errors',
      sentence: SENTENCES.degraded,
      tone: 'warning',
      look: 'status-warning',
      primary: [],
      secondary: ['Reload'],
      progress: false,
    },
    {
      name: 'disabled',
      entry: inventoryEntry('alpha', { enabled: false, phase: 'Installed' }),
      chip: 'Disabled',
      title: 'Alpha is disabled',
      sentence: SENTENCES.disabled,
      tone: 'neutral',
      look: 'quiet',
      primary: ['Enable'],
      secondary: [],
      progress: false,
    },
    {
      name: 'stopped',
      entry: inventoryEntry('alpha', { phase: 'Stopped' }),
      chip: 'Stopped',
      title: 'Alpha is stopped',
      sentence: SENTENCES.stopped,
      tone: 'neutral',
      look: 'status-info',
      primary: ['Start'],
      secondary: [],
      progress: false,
    },
    {
      name: 'failed',
      entry: inventoryEntry('alpha', { phase: 'Failed' }),
      chip: 'Did not start',
      title: "Alpha didn't start",
      sentence: unloadedFailure('failed').message,
      tone: 'error',
      look: 'status-error',
      primary: ['Retry'],
      secondary: [],
      progress: false,
    },
    {
      name: 'removing',
      entry: inventoryEntry('alpha', { phase: 'Uninstalling' }),
      chip: 'Removing',
      title: 'Removing Alpha…',
      sentence: SENTENCES.removing,
      tone: 'neutral',
      look: 'quiet',
      primary: [],
      secondary: [],
      progress: true,
    },
    {
      name: 'unknown',
      entry: inventoryEntry('alpha', { phase: 'Mystery' }),
      chip: 'Unknown',
      title: 'Alpha is in a state this version does not know',
      sentence: SENTENCES.unknown,
      tone: 'neutral',
      look: 'status-info',
      primary: [],
      secondary: [],
      progress: false,
    },
  ];

  it.each(cases)(
    '$name: the chip, the lane and the slot buttons',
    async ({ entry, chip, title, sentence, tone, look, primary, secondary, progress }) => {
      await open([entry]);

      expect(part('head-chip')?.textContent ?? null).toBe(chip);
      const lane = part('lane');
      expect(lane?.getAttribute('role')).toBe('status');
      expect(lane?.getAttribute('data-pl-tone')).toBe(tone);
      expect(lane?.textContent).toContain(title);
      expect(lane?.textContent).toContain(sentence);
      expect(lane?.getAttribute('data-pl-quiet') === 'true').toBe(look === 'quiet');
      expect(lane?.querySelector('svg')?.getAttribute('data-ov-glyph') ?? 'quiet').toBe(look);
      expect(slotButtons('slot-primary')).toEqual(primary);
      expect(slotButtons('slot-secondary')).toEqual(secondary);
      expect(part('head-progress') !== null).toBe(progress);
    },
  );

  it('opens a running plugin with its first command, says each thing once and gives no instructions', async () => {
    const pressed = vi.fn<() => void>();
    await open([inventoryEntry('alpha')], 'alpha', pressed);

    expect(slotButtons('slot-primary')).toEqual(['Open']);
    expect(slotButtons('slot-secondary')).toEqual(['Reload']);
    // No box that only says it runs: the chip in the header does.
    expect(part('lane')).toHaveAttribute('data-pl-silent', 'true');
    fireEvent.click(within(part('slot-primary')!).getByRole('button', { name: 'Open' }));
    expect(pressed).toHaveBeenCalledOnce();
  });

  it('draws no box while a plugin is switched off and on: the chip and the button say it, and nothing under them moves', async () => {
    const { h } = await open([inventoryEntry('alpha')]);
    const enter = async (enabled: boolean, phase: string) => {
      h.list.current = [inventoryEntry('alpha', { enabled, phase })];
      await act(async () => {
        h.events.emit('plugin/inventory_changed', { pluginID: 'alpha' });
        await settle();
      });
      return [part('head-chip')?.textContent, part('lane')?.getAttribute('data-pl-silent')];
    };

    expect(await enter(true, 'Stopping')).toEqual(['Stopping', 'true']);
    expect(await enter(false, 'Installed')).toEqual(['Disabled', 'true']);
    expect(await enter(true, 'Starting')).toEqual(['Starting', 'true']);
    expect(await enter(true, 'Running')).toEqual(['Running', 'true']);
  });

  it('says a quiet lane in two lines, the title and then the sentence, and no glyph', async () => {
    await open([inventoryEntry('alpha', { phase: 'Starting' })]);

    expect(
      Array.from(part('lane')?.children ?? [], (child) => `${child.tagName}: ${child.textContent}`),
    ).toEqual(['P: Starting Alpha…', `P: ${SENTENCES.starting}`]);
  });

  it('keeps the one lane element as the state moves between the two looks, so the live region announces each change', async () => {
    const { h } = await open([inventoryEntry('alpha')]);
    const lane = part('lane');
    const enter = async (phase: string) => {
      await act(async () => {
        h.events.emit('plugin/state_change', { pluginID: 'alpha', to: phase });
        await settle();
      });
    };

    await enter('Failed');
    expect(part('lane')).toBe(lane);
    expect(lane?.getAttribute('data-pl-quiet')).toBeNull();
    expect(lane?.querySelector('svg')?.getAttribute('data-ov-glyph')).toBe('status-error');

    await enter('Starting');
    expect(part('lane')).toBe(lane);
    expect(lane?.getAttribute('data-pl-quiet')).toBe('true');
    expect(lane?.querySelector('svg')).toBeNull();
    expect(lane?.textContent).toContain('Starting Alpha…');
  });
});

describe('the header', () => {
  it('names the pane by the plugin and draws the chips in order: version, origin, state last', async () => {
    await open([
      inventoryEntry('alpha', {
        origin: 'builtin',
        phase: 'Stopped',
        metadata: { version: '2.0.1' },
      }),
    ]);

    expect(screen.getByRole('region', { name: 'Alpha' })).toBe(part('detail'));
    expect(screen.getByRole('heading', { level: 2, name: 'Alpha' })).toBe(part('head-title'));
    // The lane holds one line (a kit `Line`: the chips on one baseline), and the chips are its parts.
    const chips = Array.from(part('head-meta')?.firstElementChild?.children ?? [], (chip) =>
      chip.getAttribute('data-pl-part'),
    );
    expect(chips).toEqual(['head-version', 'head-origin', 'head-chip']);
    expect(part('head-version')?.textContent).toBe('2.0.1');
    expect(part('head-origin')?.textContent).toBe('Built-in');
  });

  it('says Dev-linked for a development link, and draws no origin for an installed plugin', async () => {
    await open([inventoryEntry('alpha', { devMode: true })]);
    expect(part('head-origin')?.textContent).toBe('Dev-linked');
  });

  it('draws no origin chip and no version chip for an installed plugin with no version', async () => {
    await open([inventoryEntry('alpha', { metadata: { version: '' } })]);

    expect(part('head-origin')).toBeNull();
    expect(part('head-version')).toBeNull();
  });

  it('says the facts with a separator and the summary under them', async () => {
    await open([inventoryEntry('alpha')]);

    expect(part('facts')?.textContent).toBe('by Fixture Labs · Apache-2.0 · Fixture');
    expect(part('summary')?.textContent).toBe('The alpha plugin.');
  });

  it('omits the facts that are empty and keeps the line', async () => {
    await open([
      inventoryEntry('alpha', { metadata: { author: null, license: '', category: '' } }),
    ]);

    expect(part('facts')).not.toBeNull();
    expect(part('facts')?.textContent).toBe('');
  });

  it("draws the plugin's tile in the first column of the header: the shared tile at 28 px, with the host's own glyph until the interface loads, then the rail's glyph and hue", async () => {
    const { h } = await open([inventoryEntry('alpha')]);

    const cell = part('head-tile');
    expect(cell?.children).toHaveLength(1);
    expect(cell?.firstElementChild).toHaveAttribute('data-ov-size', '28');
    expect(cell?.firstElementChild).toHaveAttribute('data-ov-tone', 'neutral');
    expect(cell?.querySelector('svg')).toHaveAttribute('data-ov-glyph', 'package');

    act(() => {
      h.entries.set([
        {
          id: 'alpha',
          name: 'Alpha',
          phase: 'ready',
          contribution: acme({ rail: { label: 'Alpha', icon: 'server', order: 1 } }),
        },
      ]);
    });

    expect(part('head-tile')?.firstElementChild).toHaveAttribute('data-ov-tone', 'blue');
    expect(part('head-tile')?.querySelector('svg')).toHaveAttribute('data-ov-glyph', 'server');
    // The tile is decoration: the name beside it says what the plugin is.
    expect(part('head-tile')?.firstElementChild).toHaveAttribute('aria-hidden', 'true');
  });
});

describe("the actions are the model's", () => {
  it('Reload reloads the plugin', async () => {
    const { h } = await open([inventoryEntry('alpha')]);

    fireEvent.click(screen.getByRole('button', { name: 'Reload' }));
    await act(async () => {
      await settle();
    });

    expect(h.actions.reload).toHaveBeenCalledWith('alpha');
  });

  it('Start reloads a plugin that is stopped', async () => {
    const { h } = await open([inventoryEntry('alpha', { phase: 'Stopped' })]);

    fireEvent.click(screen.getByRole('button', { name: 'Start' }));
    await act(async () => {
      await settle();
    });

    expect(h.actions.reload).toHaveBeenCalledWith('alpha');
  });

  it('Enable turns the plugin on and starts it', async () => {
    const { h } = await open([inventoryEntry('alpha', { enabled: false, phase: 'Installed' })]);

    fireEvent.click(screen.getByRole('button', { name: 'Enable' }));
    await act(async () => {
      await settle();
    });

    expect(h.actions.setEnabled).toHaveBeenCalledWith('alpha', true);
    expect(h.actions.reload).toHaveBeenCalledWith('alpha');
  });

  it('Retry asks the host to start a plugin that failed again', async () => {
    const { h } = await open([inventoryEntry('alpha', { phase: 'Failed' })]);

    fireEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await act(async () => {
      await settle();
    });

    expect(h.actions.reload).toHaveBeenCalledWith('alpha');
  });

  it.each([
    ['Retry', { phase: 'Failed' }, 'rotate-cw'],
    ['Enable', { enabled: false, phase: 'Installed' }, 'power'],
    ['Start', { phase: 'Stopped' }, 'play'],
  ] as const)("draws the mock's glyph on the %s verb", async (verb, state, glyph) => {
    await open([inventoryEntry('alpha', state)]);

    expect(screen.getByRole('button', { name: verb }).querySelector('svg')).toHaveAttribute(
      'data-ov-glyph',
      glyph,
    );
  });

  it('draws the crossed-out power button on Disable in the More menu', async () => {
    await open([inventoryEntry('alpha')]);

    menuItems();

    expect(
      screen.getByRole('menuitem', { name: 'Disable', hidden: true }).querySelector('svg'),
    ).toHaveAttribute('data-ov-glyph', 'power-off');
  });

  it('Disable and Uninstall are in the More menu: Disable calls the model, Uninstall calls the page', async () => {
    const { h, onUninstall } = await open([inventoryEntry('alpha')]);

    expect(menuItems()).toEqual(['Disable', 'Uninstall…']);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Disable', hidden: true }));
    expect(h.actions.setEnabled).toHaveBeenCalledWith('alpha', false);
    // What the host would list once the plugin is off: the model reads the inventory again when the call ends.
    h.list.current = [inventoryEntry('alpha', { enabled: false, phase: 'Installed' })];

    await act(async () => {
      await settle();
    });
    expect(menuItems()).toEqual(['Uninstall…']);
    fireEvent.click(screen.getByRole('menuitem', { name: 'Uninstall…', hidden: true }));
    expect(onUninstall).toHaveBeenCalledWith('alpha');
    expect(h.actions.uninstall).not.toHaveBeenCalled();
  });
});

describe('the More menu', () => {
  it('offers Uninstall alone for a plugin that is turned off', async () => {
    await open([inventoryEntry('alpha', { enabled: false, phase: 'Installed' })]);

    expect(menuItems()).toEqual(['Uninstall…']);
  });

  it('says Unlink for a development link', async () => {
    await open([inventoryEntry('alpha', { devMode: true })]);

    expect(menuItems()).toEqual(['Disable', 'Unlink…']);
  });

  it("never offers Uninstall for the product's own plugin", async () => {
    await open([inventoryEntry('alpha', { origin: 'builtin' })]);

    expect(menuItems()).toEqual(['Disable']);
  });

  it('keeps More open across a status change but dismisses its actions when reload makes them unavailable', async () => {
    const { h, model, onUninstall } = await open([inventoryEntry('alpha')]);
    const trigger = screen.getByRole('button', { name: 'More actions for Alpha' });
    fireEvent.click(trigger, { detail: 0 });
    const menu = screen.getByRole('menu', { name: 'Actions for Alpha' });
    expect(within(menu).getByRole('menuitem', { name: 'Disable' })).toHaveFocus();
    expect(within(menu).getByRole('menuitem', { name: 'Uninstall…' })).not.toHaveAttribute(
      'aria-disabled',
    );

    await act(async () => {
      h.events.emit('plugin/state_change', { pluginID: 'alpha', to: 'Degraded' });
      await settle();
    });
    expect(screen.getByRole('menu', { name: 'Actions for Alpha' })).toBe(menu);

    const { promise, resolve: finish } = Promise.withResolvers<void>();
    h.actions.reload.mockReturnValue(promise);
    act(() => {
      model.reload('alpha');
    });
    expect(screen.queryByRole('menu')).toBeNull();
    expect(trigger).toHaveFocus();

    fireEvent.click(trigger);
    expect(screen.queryByRole('menuitem', { name: 'Disable' })).toBeNull();
    const uninstall = screen.getByRole('menuitem', { name: 'Uninstall…' });
    expect(uninstall).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(uninstall);
    expect(onUninstall).not.toHaveBeenCalled();

    await act(async () => {
      finish();
      await settle();
    });
  });

  it('draws no More button when the menu would have no items', async () => {
    await open([
      inventoryEntry('alpha', { origin: 'builtin', enabled: false, phase: 'Installed' }),
    ]);

    expect(part('head-more')).toBeNull();
    expect(part('slot-more')).toBeNull();
    expect(part('slot-secondary')).toBeNull();
    expect(screen.getByRole('button', { name: 'Enable' })).toBeInTheDocument();
  });
});

describe('work under way', () => {
  it('takes the primary slot, holds focus and returns it to Reload without reserving empty slots', async () => {
    const { h } = await open([inventoryEntry('alpha')]);
    const { promise, resolve: finish } = Promise.withResolvers<void>();
    h.actions.reload.mockImplementation(async () => {
      await promise;
    });
    const more = part('slot-more');
    expect(part('slot-primary')).toBeNull();
    const reload = screen.getByRole('button', { name: 'Reload' });
    reload.focus();

    fireEvent.click(reload);

    const progress = part('head-progress');
    expect(progress).not.toBeNull();
    expect(part('slot-primary')?.contains(progress)).toBe(true);
    const bar = screen.getByRole('progressbar', { name: 'Reloading Alpha' });
    expect(part('slot-primary')?.contains(bar)).toBe(true);
    expect(bar.getAttribute('aria-valuetext')).toBe('Reloading…');
    expect(bar.getAttribute('aria-valuenow')).toBeNull();
    expect(progress?.textContent).toBe('Reloading…');
    expect(screen.queryByRole('button', { name: 'Reload' })).toBeNull();
    expect(document.activeElement).toBe(progress);
    expect(part('slot-secondary')).toBeNull();
    expect(part('slot-more')).toBe(more);

    await act(async () => {
      finish();
      await settle();
    });
    await act(async () => {
      await settle();
    });

    expect(part('head-progress')).toBeNull();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Reload' }));
    expect(part('slot-primary')).toBeNull();
    expect(part('slot-more')).toBe(more);
  });

  it("keeps the lane quiet while the page's own work is under way, whatever notice the host's state would draw: the progress is the one presenter of the work", async () => {
    const { h } = await open([inventoryEntry('alpha', { phase: 'Stopped' })]);
    const { promise, resolve: finish } = Promise.withResolvers<void>();
    h.actions.reload.mockImplementation(async () => {
      await promise;
    });
    expect(part('lane')?.getAttribute('data-pl-quiet')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Start' }));

    expect(part('lane')?.getAttribute('data-pl-quiet')).toBe('true');

    await act(async () => {
      finish();
      await settle();
    });
    await act(async () => {
      await settle();
    });

    expect(part('lane')?.getAttribute('data-pl-quiet')).toBeNull();
  });

  it('takes no focus from anyone when the host starts the work', async () => {
    const { h } = await open([inventoryEntry('alpha')]);
    const outside = document.createElement('button');
    document.body.append(outside);
    outside.focus();

    h.list.current = [inventoryEntry('alpha', { phase: 'Starting' })];
    await act(async () => {
      h.events.emit('plugin/state_change', { pluginID: 'alpha', to: 'Starting' });
      await settle();
    });

    expect(part('head-progress')).not.toBeNull();
    expect(document.activeElement).toBe(outside);
    outside.remove();
  });

  it("says the host's word for work it started itself, with no operation of this page", async () => {
    await open([inventoryEntry('alpha', { phase: 'Starting' })]);

    expect(part('head-progress')?.textContent).toBe('Starting…');
    const bar = screen.getByRole('progressbar', { name: 'Starting Alpha' });
    expect(bar.getAttribute('aria-valuetext')).toBe('Starting…');
    expect(bar.getAttribute('aria-valuenow')).toBeNull();
  });
});

describe('the details card', () => {
  it('has a row for each fact the plugin has, and none for what it lacks', async () => {
    await open([
      inventoryEntry('alpha', {
        metadata: {
          license: '',
          category: '',
          author: null,
          capabilities: [
            'ui',
            'resource',
            'exec',
            'networker',
            'log.v2',
            'metric',
            'signals',
            'settings',
            'tools',
            'odd',
          ],
        },
      }),
    ]);

    expect(rowLabels()).toEqual(['Version', 'Signature', 'Works with', 'Source', 'Provides']);
    expect(part('card')).toHaveTextContent('Works withNot known');
    expect(part('card')).toHaveTextContent('Not recorded for this installation');
    expect(part('card')).toHaveTextContent(
      'Pages, Resources, Shell access, Port forwarding, Logs, Metrics, Events, Settings, Tools, Odd',
    );
  });

  it('says where the plugin came from', async () => {
    await open([inventoryEntry('alpha', { origin: 'builtin' })]);
    expect(part('card')).toHaveTextContent('Built into Omniview');
  });

  it('labels an archive opened from a file unsigned, regardless of its declared author', async () => {
    await open([
      inventoryEntry('alpha', {
        archiveProvenance: { kind: 'local' },
        metadata: { author: { name: 'Verified Publisher' } },
      }),
    ]);
    expect(part('card')).toHaveTextContent('Unsigned (local)');
    expect(part('card')).toHaveTextContent('Local archive');
    expect(part('card')).not.toHaveTextContent('Verified registry signature');
  });

  it('shows the registry which verified the installed archive without looking up its current listing', async () => {
    await open([
      inventoryEntry('alpha', {
        archiveProvenance: {
          kind: 'registry',
          registryID: 'team',
          registryName: 'Design team',
          registryURL: 'https://themes.example',
          verifiedSHA256: 'a'.repeat(64),
        },
      }),
    ]);
    expect(part('card')).toHaveTextContent('Verified registry signature');
    expect(part('card')).toHaveTextContent('Design team · https://themes.example');
    expect(part('card')).not.toHaveTextContent('Unsigned');
  });

  it('labels a development link unsigned and names its source', async () => {
    await open([inventoryEntry('alpha', { devMode: true })]);
    expect(part('card')).toHaveTextContent('Unsigned (local)');
    expect(part('card')).toHaveTextContent('Linked from a source folder');
  });

  it('keeps the installed date, channel and requirements together, with the repository link in the header', async () => {
    await open([
      inventoryEntry('alpha', {
        releaseChannel: 'beta',
        installedAt: '2026-11-02T12:00:00Z',
        metadata: {
          repository: 'example.test/repo',
          website: 'https://example.test',
          requires: { connections: [{ plugin: 'gadgets' }, { plugin: 'gadgets' }] },
        },
      }),
    ]);

    expect(rowLabels()).toEqual([
      'Version',
      'Signature',
      'Works with',
      'Requires',
      'Source',
      'Installed',
      'Channel',
      'Provides',
      'Website',
    ]);
    expect(part('card')).toHaveTextContent('Nov 2, 2026');
    expect(part('card')).toHaveTextContent('Requiresgadgets');
    expect(screen.getByRole('link', { name: 'Repository' })).toHaveAttribute(
      'href',
      'https://example.test/repo',
    );
  });
});

describe('what a plugin reads of another and shares', () => {
  const owner = inventoryEntry('gadgets', {
    metadata: { name: 'Gadgets' },
    lends: [{ type: '*' }],
  });
  const pairs = (operations: readonly string[], ...types: readonly string[]) =>
    operations.flatMap((operation) => types.map((type) => ({ operation, type })));
  const borrower = (over: Partial<Parameters<typeof inventoryEntry>[1]> = {}) =>
    inventoryEntry('alpha', {
      metadata: { requires: { connections: [{ plugin: 'gadgets' }] } },
      connectionAccess: [
        { plugin: 'gadgets', pairs: pairs(['catalog', 'get'], 'core/v1/Widget', 'acme.example/*') },
      ],
      ...over,
    });

  it('counts many types, with the list behind the count, and words the credential capability as what there are many of', async () => {
    await open([
      inventoryEntry('alpha', {
        metadata: { capabilities: ['credential', 'visuals'] },
        lends: [
          { type: 'acme:/widgets' },
          { type: 'acme:a.example/*' },
          { type: 'acme:b.example/*' },
          { type: 'acme:c.example/*' },
        ],
      }),
    ]);
    expect(part('card')).toHaveTextContent('Shares4 types, for reading');
    expect(part('card')?.querySelector('[data-ov-tip]')).toHaveAttribute(
      'data-ov-tip',
      'Widgets, all of a.example, all of b.example, all of c.example',
    );
    expect(part('card')).toHaveTextContent('Credentials, Resource icons');
  });

  it('names each type by its own word, not by the pattern that selects it', async () => {
    await open([
      inventoryEntry('alpha', {
        lends: [
          { type: 'acme:/widgets' },
          { type: 'acme:acme.example/gadgetclaims' },
          { type: 'acme:other.example/*' },
        ],
      }),
    ]);
    expect(part('card')).toHaveTextContent(
      'SharesWidgets, Gadgetclaims, all of other.example, for reading',
    );
  });

  it('says which of the lent types can be changed where only some can', async () => {
    await open([
      inventoryEntry('alpha', {
        lends: [{ type: 'acme:/widgets', changes: true }, { type: 'acme:/gadgets' }],
      }),
    ]);
    expect(part('card')).toHaveTextContent(
      'SharesWidgets, Gadgets, for reading; Widgets can be changed too',
    );
  });

  const changing = Array.from({ length: 12 }, (_, at) => ({
    type: `acme:/kind${String(at)}`,
    changes: true,
  }));
  const readOnly = [{ type: 'acme:/overlays' }, { type: 'acme:/buffers' }];

  it.each([
    ['last', [...changing, ...readOnly]],
    ['first', [...readOnly, ...changing]],
  ])('counts every lent type, with the ones for reading %s', async (_, lends) => {
    await open([inventoryEntry('alpha', { lends })]);
    expect(part('card')).toHaveTextContent('Shares14 types, for reading; 12 can be changed too');
    const tip = part('card')?.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip') ?? '';
    expect(tip).toContain('Overlays');
    expect(tip.split('Can be changed: ')[1]).not.toContain('Overlays');
  });

  it('tells two lent types of one word apart by their group', async () => {
    await open([
      inventoryEntry('alpha', {
        lends: [{ type: 'acme:a.example/items', changes: true }, { type: 'acme:b.example/items' }],
      }),
    ]);
    expect(part('card')).toHaveTextContent(
      'SharesItems (a.example), Items (b.example), for reading; Items (a.example) can be changed too',
    );
  });

  it('keeps apart two lent types that differ only past the length a row holds', async () => {
    const long = `acme:${'cluster.'.repeat(10)}io/`;
    await open([
      inventoryEntry('alpha', {
        lends: [{ type: `${long}notes` }, { type: `${long}items`, changes: true }],
      }),
    ]);
    expect(part('card')).toHaveTextContent('for reading; Items can be changed too');
    expect(part('card')).toHaveTextContent('SharesNotes, Items,');
  });

  it('says the whole pattern where two lent types have one word and one group', async () => {
    await open([
      inventoryEntry('alpha', {
        lends: [{ type: 'kind-a:core/notes' }, { type: 'kind-b:core/notes', changes: true }],
      }),
    ]);
    expect(part('card')).toHaveTextContent(
      'SharesNotes (kind-a:core/notes), Notes (kind-b:core/notes), for reading; Notes (kind-b:core/notes) can be changed too',
    );
  });

  it("says what a plugin reads through another, by that plugin's name", async () => {
    await open([borrower(), owner]);

    expect(part('card')).toHaveTextContent(
      'ReadsThrough Gadgets: Read Widget, all of acme.example.',
    );
  });

  const given = (...of: ReturnType<typeof pairs>) => ({
    connectionAccess: [{ plugin: 'gadgets', pairs: of }],
  });
  const nodesAndClaims = [
    ...pairs(['catalog', 'get', 'update'], 'acme:/nodes', 'acme:acme.example/claims'),
  ];
  const pools = pairs(['catalog', 'get'], 'acme:acme.example/pools');

  it('says what is read and what is changed apart, as the host says they are given', async () => {
    await open([borrower(given(...nodesAndClaims, ...pools)), owner]);

    expect(part('card')).toHaveTextContent(
      'ReadsThrough Gadgets: Read Nodes, Claims, Pools. Change Nodes, Claims.',
    );
  });

  it('says nothing that the host does not say is given, whatever the manifest asks', async () => {
    await open([
      borrower({
        metadata: {
          requires: {
            connections: [
              { plugin: 'gadgets', operations: ['update'], resource_types: ['acme/secrets'] },
            ],
          },
        },
        connectionAccess: [],
      }),
      owner,
    ]);

    expect(part('card')).not.toHaveTextContent('Secrets');
  });

  it('says which pairs the owner does not offer, beside what is given', async () => {
    await open([
      borrower({
        ...given(...nodesAndClaims),
        refusedRequirements: [{ plugin: 'gadgets', code: 'NOT_OFFERED', missing: pools }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Through Gadgets: Read Nodes, Claims. Change Nodes, Claims. Gadgets doesn't offer: Read Pools.",
    );
  });

  it('names what a required connection misses, and says nothing of what it would read', async () => {
    await open([
      borrower({
        ...given(),
        refusedRequirements: [{ plugin: 'gadgets', code: 'GRANT_DENIED', missing: pools }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent("Gadgets doesn't offer: Read Pools.");
    expect(part('card')).not.toHaveTextContent('Through Gadgets');
  });

  it('says part of a group that is offered in part, on both sides', async () => {
    const part_ = [{ operation: 'get', type: 'acme.example/*', partly: true }];
    await open([
      borrower({
        ...given(...part_),
        refusedRequirements: [{ plugin: 'gadgets', code: 'NOT_OFFERED', missing: part_ }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Through Gadgets: Read part of acme.example. Gadgets doesn't offer all of acme.example.",
    );
    expect(part('card')).not.toHaveTextContent("doesn't offer: Read part of");
  });

  it('says which of the ways of reading a type is not offered, and not that the type is both read and not offered', async () => {
    const missing = [...pairs(['enumerate'], 'acme:/nodes', 'acme:acme.example/claims'), ...pools];
    await open([
      borrower({
        ...given(...pairs(['catalog', 'get'], 'acme:/nodes', 'acme:acme.example/claims')),
        refusedRequirements: [{ plugin: 'gadgets', code: 'NOT_OFFERED', missing }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Through Gadgets: Read Nodes, Claims. Gadgets doesn't offer: Read Pools. It also doesn't offer to list Nodes, Claims.",
    );
  });

  it('says the ways of reading that are missing by what each does', async () => {
    const missing = [
      ...pairs(['catalog', 'get'], 'acme:/nodes'),
      ...pairs(['enumerate'], 'acme:acme.example/claims'),
    ];
    await open([
      borrower({
        ...given(
          ...pairs(['enumerate'], 'acme:/nodes'),
          ...pairs(['get'], 'acme:acme.example/claims'),
        ),
        refusedRequirements: [{ plugin: 'gadgets', code: 'NOT_OFFERED', missing }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Gadgets doesn't offer to describe or open Nodes, or to list Claims.",
    );
  });

  it('says of a group that is read whole and changed in part that not all of it can be changed', async () => {
    const changed = [{ operation: 'update', type: 'acme.example/*', partly: true }];
    await open([
      borrower({
        ...given(...pairs(['get'], 'acme.example/*'), ...changed),
        refusedRequirements: [{ plugin: 'gadgets', code: 'NOT_OFFERED', missing: changed }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Read all of acme.example. Change part of acme.example. Gadgets doesn't offer to change all of acme.example.",
    );
  });

  it('says of a group that is read and not listed that none of it is listed', async () => {
    await open([
      borrower({
        ...given(...pairs(['get'], 'acme.example/*')),
        refusedRequirements: [
          {
            plugin: 'gadgets',
            code: 'NOT_OFFERED',
            missing: pairs(['enumerate'], 'acme.example/*'),
          },
        ],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent("Gadgets doesn't offer to list acme.example.");
  });

  it('says of a required group offered in part that not all of it is offered', async () => {
    const part_ = [{ operation: 'get', type: 'acme.example/*', partly: true }];
    await open([
      borrower({
        ...given(),
        refusedRequirements: [{ plugin: 'gadgets', code: 'GRANT_DENIED', missing: part_ }],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent("Gadgets doesn't offer all of acme.example.");
  });

  it('says the group of two types of one word wherever either stands, so that what is changed or missing is told apart', async () => {
    await open([
      borrower({
        ...given(
          ...pairs(['get'], 'acme:/nodes', 'acme:other.example/nodes'),
          ...pairs(['update'], 'acme:/nodes'),
        ),
        refusedRequirements: [
          {
            plugin: 'gadgets',
            code: 'NOT_OFFERED',
            missing: pairs(['update'], 'acme:other.example/nodes'),
          },
        ],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Read Nodes (core), Nodes (other.example). Change Nodes (core). Gadgets doesn't offer: Change Nodes (other.example).",
    );
  });

  it('counts the types of a long list instead of leaving them out', async () => {
    const many = Array.from({ length: 15 }, (_, index) => `acme/t${String(index)}`);
    await open([
      borrower(given(...pairs(['get'], ...many), ...pairs(['update'], ...many, 'acme:/*'))),
      owner,
    ]);

    expect(part('card')).toHaveTextContent('T11 and 3 more.');
    expect(part('card')).toHaveTextContent('T13, T14, all of the core group.');
  });

  it('names a change that stands after a thousand reads, and counts the reads truly', async () => {
    const reads = pairs(
      ['catalog', 'get', 'enumerate'],
      ...Array.from({ length: 340 }, (_, index) => `acme/a${String(index)}`),
    );
    await open([borrower(given(...reads, ...pairs(['get', 'update'], 'acme:/secrets'))), owner]);

    expect(part('card')).toHaveTextContent('and 329 more. Change Secrets.');
  });

  it('tells apart two types of one word by their group, and keeps the group of a long one', async () => {
    const long = `acme:${'a'.repeat(100)}/*`;
    await open([
      borrower(
        given(
          ...pairs(
            ['update'],
            'acme:/nodes',
            'acme:other.example/nodes',
            long,
            `acme:${'a'.repeat(99)}b/*`,
          ),
        ),
      ),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      'Change Nodes (core), Nodes (other.example), all of aaaa',
    );
    expect(part('card')).toHaveTextContent('aaab.');
  });

  it('puts an owner that gives before owners that are not there, whatever is asked of them', async () => {
    const absent = Array.from({ length: 12 }, (_, index) => `dummy${String(index)}`);
    await open([
      borrower({
        connectionAccess: [
          ...absent.map((plugin) => ({ plugin, pairs: pairs(['get'], 'acme/x') })),
          { plugin: 'gadgets', pairs: pairs(['update'], 'acme/widgets') },
        ],
        refusedRequirements: absent.map((plugin) => ({ plugin, code: 'OWNER_UNAVAILABLE' })),
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent('ReadsThrough Gadgets: Change Widgets.');
  });

  it('names a change that stands after a thousand reads, and words a long group before it cuts it', async () => {
    const reads = pairs(
      ['get'],
      ...Array.from({ length: 1000 }, (_, index) => `acme/t${String(index)}`),
    );
    const group = `${'a'.repeat(100)}/*`;
    await open([borrower(given(...reads, ...pairs(['update'], 'acme/secrets', group))), owner]);

    expect(part('card')).toHaveTextContent('Change Secrets, all of aaaa');
  });

  it('names an owner that gives no pair and no reason as not there', async () => {
    await open([borrower(given()), owner]);

    expect(part('card')).toHaveTextContent("Gadgets isn't installed or didn't start.");
  });

  it('names a thirteenth owner that gives something, before those that give nothing', async () => {
    const nothing = Array.from({ length: 12 }, (_, index) => ({
      plugin: `dummy${String(index)}`,
      pairs: [],
    }));
    await open([
      borrower({
        connectionAccess: [
          ...nothing,
          { plugin: 'gadgets', pairs: pairs(['update'], 'acme/widgets') },
        ],
      }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent('ReadsThrough Gadgets: Change Widgets.');
  });

  it('says that an export of every type holds back the sensitive ones', async () => {
    await open([owner]);

    expect(part('card')).toHaveTextContent('SharesEvery type that is not sensitive, for reading');
  });

  it('does not say that every type can be changed where every type is only read', async () => {
    await open([
      inventoryEntry('alpha', {
        lends: [{ type: '*' }, { type: 'acme.example/*', changes: true }],
      }),
    ]);

    expect(part('card')).toHaveTextContent(
      'SharesEvery type that is not sensitive, for reading; all of acme.example can be changed too',
    );
  });

  it('says that an owner that reads this plugin in turn is left out', async () => {
    await open([
      borrower({ refusedRequirements: [{ plugin: 'gadgets', code: 'DEPENDENCY_CYCLE' }] }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent(
      "Gadgets reads this plugin too, so it isn't started for it.",
    );
  });

  it('calls an owner that has no name by its id', async () => {
    await open([borrower(), inventoryEntry('gadgets', { metadata: { name: '' } })]);

    expect(part('card')).toHaveTextContent('Through gadgets: ');
  });

  it('says why an optional requirement gives nothing', async () => {
    await open([
      borrower({ refusedRequirements: [{ plugin: 'gadgets', code: 'GRANT_DENIED' }] }),
      owner,
    ]);

    expect(part('card')).toHaveTextContent("Gadgets doesn't share what it asks for.");
  });
});

describe('the empty pane', () => {
  it('says to choose a plugin when none is', async () => {
    await open([inventoryEntry('alpha')], null);

    expect(screen.getByText('Select a plugin')).toBeTruthy();
    expect(
      screen.getByText('Choose a plugin in the list to see what it does and how it is doing.'),
    ).toBeTruthy();
    expect(part('detail-empty')).not.toBeNull();
    expect(part('head')).toBeNull();
  });

  it('says it too for an id the list does not have', async () => {
    await open([inventoryEntry('alpha')], 'gone');

    expect(part('detail-empty')).not.toBeNull();
  });
});

describe('what a plugin wrote', () => {
  it("never reaches the document: a failed plugin's lane says the host's sentence", async () => {
    const poisoned: InventoryEntry & { readonly lastError: string } = {
      ...inventoryEntry('alpha', { phase: 'Failed' }),
      lastError: 'SECRET /Users/someone/.omniview/plugins/alpha: exit status 2',
    };
    await open([poisoned]);

    expect(document.body.textContent).not.toContain('SECRET');
    expect(document.body.innerHTML).not.toContain('/Users/someone');
    expect(part('lane')?.textContent).toContain("didn't start");
  });
});

describe('a plugin that does not fit', () => {
  const refused = (fit: string) =>
    inventoryEntry('alpha', {
      phase: 'Failed',
      incompatible: {
        pluginProtocol: 1,
        accepted: { oldest: 1, newest: 1 },
        wire: true,
        contract: true,
      },
      unfit: {
        fit,
        lacks: [
          { surface: 'host/kit@0', needs: 19, has: 17 },
          { surface: 'host/kit@0', item: 'export:usageScale' },
        ],
        more: 3,
      },
    });

  it('too new: says so in the lane, and draws no button that leads nowhere', async () => {
    await open([refused('too-new')]);

    expect(part('lane')).toHaveTextContent('needs a newer Omniview');
    expect(part('card')).not.toHaveTextContent('Works with');
    // No app update service and no listing here: neither button has anywhere to go.
    expect(part('fit-actions')).toBeNull();
  });

  it('for an older Omniview with no listing: offers no version to choose', async () => {
    await open([refused('too-old')]);

    expect(part('lane')).toHaveTextContent('Install another version of this plugin.');
    expect(part('lane')).not.toHaveTextContent('registry');
    expect(screen.queryByRole('button', { name: 'Choose version' })).toBeNull();
  });

  it('lists what is lacking on the Status tab', async () => {
    await open([refused('missing')]);

    fireEvent.click(screen.getByRole('tab', { name: 'Status' }));

    const lacks = part('lacks')!;
    expect(
      within(lacks)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual([
      'host/kit@0: needs 19, has 17',
      'export:usageScale in host/kit@0: not here',
      '3 more',
    ]);
  });

  it('says of an unknown key that it is not known, not that it is not there', async () => {
    await open([
      inventoryEntry('alpha', {
        phase: 'Failed',
        incompatible: {
          pluginProtocol: 1,
          accepted: { oldest: 1, newest: 1 },
          wire: true,
          contract: true,
        },
        unfit: { fit: 'missing', lacks: [{ surface: 'plugin.yaml', item: 'key:sparkles' }] },
      }),
    ]);

    expect(part('lane')).toHaveTextContent(
      'plugin.yaml has "sparkles", which this Omniview does not know.',
    );
    fireEvent.click(screen.getByRole('tab', { name: 'Status' }));
    expect(
      within(part('lacks')!)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['"sparkles" in plugin.yaml: not known here']);
  });

  it('a plugin that was judged and fits says so in the details', async () => {
    await open([inventoryEntry('alpha', { fits: true })]);

    expect(part('card')).toHaveTextContent('Works with✓ This Omniview');
  });
});
