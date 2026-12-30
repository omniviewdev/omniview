import type {
  ExtensionEdge,
  ExtensionManifest,
  ExtensionOffer,
  ExtensionPoint,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { proseOf } from '@omniviewdev/runtime/ui/testing';
import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell';
import { installPopover } from '../../../shell/notices/testing';
import type { PluginSource } from '../../loader/pluginSource';
import {
  ExtensionAuthority,
  type ExtensionSource,
  type ExtensionSwitches,
} from '../extensions/extensionAuthority';
import { ExtensionAuthorityContext } from '../extensions/extensionAuthorityContext';
import { ExtensionSettingsContext } from '../extensions/extensionSettingsContext';
import type { ExtensionSettings, SwitchWrite } from '../extensions/extensionSettings';
import type { HostPageProps } from '../../../shell/hostPages';
import { createSlotSwitch } from '../extensions/slotSwitch';
import { type SlotSwitch } from '../../../shell/slotSwitch';
import { extensionsPage } from './ExtensionsPage';

// The Extensions page on the real authority (EX5b): what it lists of the points and the extensions at them in every state, what each row says in its two lines, what the switches do, and what it says when the host saved a change and did not take it into effect. jsdom lays nothing out, so
// the table's region gets the size a browser would give it and its rows are in view.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 1117 : 0;
  },
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => undefined);
});

const point = 'owner/tabs';
const definition = { protocol: 'owner/item@1', kind: 'view', fields: { kind: 'string' } } as const;
const tabs = {
  ...definition,
  id: 'tabs',
  placement: 'detail-tab',
  label: 'Detail tabs',
  contract: { package: '@unit/points', version: '1.2.0', export: 'tabs' },
} as const satisfies ExtensionPoint;
const detail = {
  ...definition,
  id: 'detail',
  label: 'Detail',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const quiet = {
  ...definition,
  id: 'quiet',
  label: 'Quiet',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const gated = {
  ...definition,
  id: 'gated',
  label: 'Gated',
  requests: ['kind'],
} as const satisfies ExtensionOffer;
const stale = {
  ...definition,
  id: 'stale',
  label: 'Stale',
  requests: ['kind'],
  fields: { kind: 'string', extra: 'string' },
} as const satisfies ExtensionOffer;

function source(
  id: string,
  points: readonly ExtensionPoint[],
  offers: readonly ExtensionOffer[],
  bindings: readonly ExtensionEdge[],
  name: string,
  more: Partial<ExtensionSource> = {},
): ExtensionSource {
  const manifest: ExtensionManifest = { schemaVersion: 2, id, points, offers, bindings };
  return {
    id,
    generation: `generation-${id}`,
    manifest: JSON.stringify(manifest),
    ordinaryReady: points.length > 0,
    name,
    ...more,
  };
}

const owner = source('owner', [tabs], [], [], 'Owner', { version: '2.0.0', dev: true });
const peer = source(
  'peer',
  [],
  [detail, quiet, gated],
  [
    { offer: 'detail', target: point },
    { offer: 'quiet', target: point },
    { offer: 'gated', target: point, when: [{ field: 'kind', equals: 'Thing' }] },
  ],
  'Peer',
  { version: '0.4.0' },
);
const older = source('older', [], [stale], [{ offer: 'stale', target: point }], 'Older');
const refused = source('gone', [], [], [], 'Gone', {
  error: 'extensions.v2.json could not be read.',
});

/** The window's switches as a store the test drives; a write answers what the test says. */
function switches(
  answer: () => Promise<SwitchWrite>,
  live: ExtensionSwitches = { enabled: true, disabled: new Set() },
) {
  const store: ExtensionSettings = {
    getSnapshot: () => live,
    subscribe: () => () => undefined,
    settled: async () => undefined,
    setOfferOff: vi.fn(async () => answer()),
    setEnabled: vi.fn(async () => answer()),
  };
  return store;
}

const tabsStore = {
  getSnapshot: () => ({}),
  selectors: { tab: () => undefined },
  setPageState: vi.fn(),
} as unknown as TabsStore;
const plugins = {
  getSnapshot: () => [],
  subscribe: () => () => undefined,
} as unknown as PluginSource;
const applied = async (): Promise<SwitchWrite> => ({ applied: true, message: '' });

async function drawn(
  settings: ExtensionSettings,
  patch: {
    readonly startupOff?: boolean;
    readonly overlay?: SlotSwitch;
    readonly sources?: readonly ExtensionSource[];
  } = {},
) {
  const authority = new ExtensionAuthority();
  await authority.replaceSources(patch.sources ?? [owner, peer, older, refused]);
  if (patch.sources === undefined) {
    const [binding, second] = authority.point(point);
    authority.diagnostics.failed(binding, 'render', new Error('boom'));
    authority.diagnostics.timed(second, 'load', 1400);
  }

  if (patch.startupOff === true) {
    authority.setStartupOverride(true);
  }

  const props: HostPageProps = {
    tabs: tabsStore,
    tabId: 't1',
    plugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    slots: patch.overlay,
  };
  const view = render(
    <ExtensionAuthorityContext.Provider value={authority}>
      <ExtensionSettingsContext.Provider value={settings}>
        <extensionsPage.Page {...props} />
      </ExtensionSettingsContext.Provider>
    </ExtensionAuthorityContext.Provider>,
  );
  return { authority, view };
}

const tableOf = () => screen.getByRole('region', { name: 'Extensions' });

/** The State field, pinned in the panel that the filter bar's Filter button opens. */
async function stateMenu(user: ReturnType<typeof userEvent.setup>) {
  installPopover();
  await user.click(
    within(screen.getByRole('group', { name: 'Search and filter Extensions' })).getByRole(
      'button',
      { name: 'Add filter' },
    ),
  );
  const panel = screen.getByRole('dialog', { name: 'Filter fields' });
  await user.click(
    panel.querySelector<HTMLButtonElement>('button[data-ov-filter-section="state"]')!,
  );
  return within(within(panel).getByRole('group', { name: 'State values' }));
}

/** What the menu counts beside a state, once it has counted. */
async function counted(values: Awaited<ReturnType<typeof stateMenu>>, name: string, count: string) {
  await waitFor(() => {
    expect(
      values
        .getByRole('checkbox', { name })
        .closest('[data-ov-part="filter-option"]')
        ?.querySelector('[data-ov-part="count-box"]'),
    ).toHaveTextContent(count);
  });
}

describe('what the page lists', () => {
  it('heads the page with its glyph and its name alone', async () => {
    const { authority } = await drawn(switches(applied));
    const heading = screen.getByRole('heading', { level: 1, name: 'Extensions' });
    expect(heading.closest('header')?.querySelector('[data-ov-header-tile] svg')).toHaveAttribute(
      'data-ov-glyph',
      'puzzle',
    );
    authority.dispose();
  });

  it('lists the owner, its point and the extensions at it in the order the host takes them, each in its state, and says in two lines what is wrong and what to do about it', async () => {
    const { authority } = await drawn(switches(applied));
    const table = tableOf();
    expect(within(table).getByText('Owner 2.0.0')).toBeInTheDocument();
    expect(within(table).getByText('generation generati · dev-served')).toBeInTheDocument();
    expect(within(table).getByText('Detail tabs')).toBeInTheDocument();
    expect(within(table).getByText('Peer › Detail')).toBeInTheDocument();
    expect(within(table).getByText('Failed')).toBeInTheDocument();
    expect(within(table).getByText('It failed: boom')).toBeInTheDocument();
    expect(
      within(table).getByText(
        'It was built for a different definition of owner/item@1 than the owner declares.',
      ),
    ).toBeInTheDocument();
    expect(
      within(table).getByText("Rebuild it against the owner's current contract."),
    ).toBeInTheDocument();
    expect(within(table).getByText('Refused plugins')).toBeInTheDocument();
    expect(within(table).getByText('extensions.v2.json could not be read.')).toBeInTheDocument();
    expect(within(table).getByText(/^1400 ms load \(slow\) · 0 backend calls/)).toBeInTheDocument();
    authority.dispose();
  });

  it('says that an active extension with a condition shows where it holds, not that it shows', async () => {
    const { authority } = await drawn(switches(applied));
    expect(within(tableOf()).getByText('Shows when kind equals Thing')).toBeInTheDocument();
    authority.dispose();
  });

  it('says that only a running plugin\u2019s extensions are listed, and lists the installed plugin that is not running with the sentence why', async () => {
    const { authority } = await drawn(switches(applied));
    expect(
      screen.getByText('Only a running plugin\u2019s extensions are listed.'),
    ).toBeInTheDocument();
    act(() => {
      authority.setNotRunning([
        {
          id: 'sleepy',
          name: 'Sleepy',
          version: '1.0.0',
          sentence: 'Turned off, so nothing of its extensions is read. Turn it on to read them.',
        },
      ]);
    });
    const table = tableOf();
    expect(await within(table).findAllByText('Not running')).toHaveLength(2);
    expect(within(table).getByText('Sleepy 1.0.0')).toBeInTheDocument();
    expect(
      within(table).getByText(
        'Turned off, so nothing of its extensions is read. Turn it on to read them.',
      ),
    ).toBeInTheDocument();
    authority.dispose();
  });

  it('counts a plugin that was refused: the State menu and the count say one refused when it is all there is', async () => {
    const { authority } = await drawn(switches(applied), { sources: [refused] });
    expect(screen.getByText('1 extension')).toBeInTheDocument();
    expect(within(tableOf()).getByText('Gone')).toBeInTheDocument();
    await counted(await stateMenu(userEvent.setup()), 'Refused', '1');
    authority.dispose();
  });

  it('says in part of a plugin made in part for a later Omniview, which is neither refused nor counted as refused', async () => {
    const later = source(
      'later',
      [],
      [{ ...detail, id: 'new', badge: 'new' } as unknown as ExtensionOffer],
      [{ offer: 'new', target: point }],
      'Later',
    );
    const { authority } = await drawn(switches(applied), { sources: [owner, later] });
    const table = tableOf();
    expect(within(table).getByText('Needs a newer Omniview')).toBeInTheDocument();
    expect(within(table).getByText('Left out: offers.new.badge')).toBeInTheDocument();
    expect(within(table).getByText('In part')).toBeInTheDocument();
    expect(within(table).queryByText('Refused')).toBeNull();
    await counted(await stateMenu(userEvent.setup()), 'Refused', '0');
    authority.dispose();
  });

  it('filters by the states chosen in the State menu, and by what is typed, and says when nothing matches', async () => {
    const { authority } = await drawn(switches(applied));
    const user = userEvent.setup();
    const states = await stateMenu(user);
    await user.click(states.getByRole('checkbox', { name: 'Refused' }));
    expect(within(tableOf()).queryByText('Peer › Quiet')).toBeNull();
    expect(within(tableOf()).getByText('Older › Stale')).toBeInTheDocument();
    await user.click(states.getByRole('checkbox', { name: 'Failed' }));
    expect(within(tableOf()).getByText('Peer › Detail')).toBeInTheDocument();
    await user.type(
      screen.getByRole('searchbox', { name: 'Search Extensions' }),
      'nothing like this{Enter}',
    );
    expect(screen.getByText('No Extensions match')).toBeInTheDocument();
    await user.clear(screen.getByRole('searchbox', { name: 'Search Extensions' }));
    await waitFor(() => {
      expect(within(tableOf()).getByText('Older › Stale')).toBeInTheDocument();
    });
    authority.dispose();
  });

  it('says that the host started with every extension off, which the switches cannot change', async () => {
    const { authority } = await drawn(switches(applied), { startupOff: true });
    expect(screen.getByText('Started with every extension off for this run.')).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Extensions on' })).toHaveAttribute(
      'aria-checked',
      'false',
    );
    expect(screen.getByRole('switch', { name: 'Extensions on' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    authority.dispose();
  });
});

describe('the switches', () => {
  it('turns one extension off through the settings, by its qualified ID, and says nothing when the host took it into effect', async () => {
    const settings = switches(applied);
    const { authority } = await drawn(settings);
    await userEvent.setup().click(screen.getByRole('switch', { name: 'Peer › Quiet' }));
    expect(settings.setOfferOff).toHaveBeenCalledWith('peer/quiet', true);
    expect(screen.queryByText(/is not off yet/)).toBeNull();
    authority.dispose();
  });

  it('says that an extension is off, with the sentence that says why, once the authority is told', async () => {
    const { authority } = await drawn(switches(applied));
    expect(within(tableOf()).queryByText('Turned off on the Extensions page.')).toBeNull();
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['peer/quiet']) });
    });
    const table = tableOf();
    expect(
      await within(table).findByText('Turned off on the Extensions page.'),
    ).toBeInTheDocument();
    expect(within(table).getByText('Off')).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Peer › Quiet' })).toHaveAttribute(
      'aria-checked',
      'false',
    );
    authority.dispose();
  });

  it('shows the host\u2019s own sentence when it saved a change and did not take it into effect, and the switch shows the live state', async () => {
    const settings = switches(async () => ({
      applied: false,
      message: 'Saved. It takes effect when Omniview restarts.',
    }));
    const { authority } = await drawn(settings);
    const user = userEvent.setup();
    await user.click(screen.getByRole('switch', { name: 'Peer › Quiet' }));
    expect(
      await screen.findByText('Saved. It takes effect when Omniview restarts.'),
    ).toBeInTheDocument();
    expect(screen.getByText('Peer › Quiet is not off yet')).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Peer › Quiet' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));
    expect(screen.queryByText('Saved. It takes effect when Omniview restarts.')).toBeNull();
    authority.dispose();
  });

  it('turns every extension off with its own switch', async () => {
    const settings = switches(applied);
    const { authority } = await drawn(settings);
    await userEvent.setup().click(screen.getByRole('switch', { name: 'Extensions on' }));
    expect(settings.setEnabled).toHaveBeenCalledWith(false);
    authority.dispose();
  });

  it('turns the extension slots on and off, and says what the switch is', async () => {
    const overlay = createSlotSwitch();
    const { authority } = await drawn(switches(applied), { overlay });
    const toggle = screen.getByRole('switch', { name: 'Show extension slots' });
    expect(toggle).toHaveAttribute('aria-checked', 'false');
    await userEvent.setup().click(toggle);
    expect(overlay.on).toBe(true);
    expect(screen.getByRole('switch', { name: 'Show extension slots' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
    authority.dispose();
  });
});

describe('the focus', () => {
  it('goes to the switch of the row that took the place of the one that held it when its extensions go, and not to the document', async () => {
    const { authority } = await drawn(switches(applied));
    const quietSwitch = screen.getByRole('switch', { name: 'Peer › Quiet' });
    quietSwitch.focus();
    expect(document.activeElement).toBe(quietSwitch);
    await act(async () => {
      authority.retireSource('peer');
      await Promise.resolve();
    });
    expect(screen.queryByRole('switch', { name: 'Peer › Quiet' })).toBeNull();
    expect(document.activeElement).not.toBe(document.body);
    expect(document.activeElement).toHaveAttribute('role', 'switch');
    authority.dispose();
  });

  it('goes to the search when the filter takes the last row, since no switch is left to take it', async () => {
    const { authority } = await drawn(switches(applied));
    act(() => {
      authority.setSwitches({ enabled: true, disabled: new Set(['peer/quiet']) });
    });
    const user = userEvent.setup();
    await user.click((await stateMenu(user)).getByRole('checkbox', { name: 'Off' }));
    const quietSwitch = await screen.findByRole('switch', { name: 'Peer › Quiet' });
    quietSwitch.focus();
    expect(document.activeElement).toBe(quietSwitch);
    await act(async () => {
      authority.setSwitches({ enabled: true, disabled: new Set() });
      await Promise.resolve();
    });
    expect(screen.queryByRole('switch', { name: 'Peer › Quiet' })).toBeNull();
    expect(screen.getByRole('searchbox', { name: 'Search Extensions' })).toHaveFocus();
    authority.dispose();
  });
});

describe('a window without extensions', () => {
  it('says so where the page would be', () => {
    const props: HostPageProps = {
      tabs: tabsStore,
      tabId: 't1',
      plugins,
      onRetry: vi.fn(),
      openPlugin: vi.fn(),
    };
    render(<extensionsPage.Page {...props} />);
    expect(screen.getByText("Extensions aren't available here")).toBeInTheDocument();
  });
});

describe('what an item offered to a point of the host adds', () => {
  const status = {
    protocol: 'host/status-item@1',
    kind: 'item',
    id: 'status',
    label: 'Status',
    requests: [],
  } as const satisfies ExtensionOffer;
  const alerts = {
    protocol: 'host/top-item@1',
    kind: 'item',
    id: 'alerts',
    label: 'Alerts',
    requests: [],
  } as const satisfies ExtensionOffer;
  const pulse = source(
    'pulse',
    [],
    [status, alerts],
    [
      { offer: 'status', target: 'host/status-bar' },
      { offer: 'alerts', target: 'host/top-bar' },
    ],
    'Pulse',
  );
  const longText = async (sources: readonly ExtensionSource[]) => {
    const { authority } = await drawn(switches(applied), { sources });
    const text = proseOf(tableOf()).map((found) => found.text);
    cleanup();
    authority.dispose();
    return text;
  };

  it('lists them in the points of the host as it lists any offer, and says nothing the page did not say without them', async () => {
    const without = await longText([owner, peer]);
    const { authority } = await drawn(switches(applied), { sources: [owner, peer, pulse] });
    const table = tableOf();
    expect(within(table).getByText('Pulse › Status')).toBeInTheDocument();
    expect(within(table).getByText('Pulse › Alerts')).toBeInTheDocument();
    expect(within(table).getAllByText('Active')).not.toHaveLength(0);
    cleanup();
    authority.dispose();
    expect(await longText([owner, peer, pulse])).toEqual(without);
  });
});
