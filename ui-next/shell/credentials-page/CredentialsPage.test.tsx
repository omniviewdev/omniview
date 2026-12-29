import { HoverCardHost, MenuHost, TooltipHost } from '@omniviewdev/kit';
import { heldDrafts } from '../core/drafts';
import { fieldLabel, typeTitle } from './core/titles';
import { kindOf } from './core/kinds';
import {
  act,
  cleanup,
  createEvent,
  fireEvent,
  render,
  screen,
  within,
  type RenderResult,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { Activity, type ReactElement } from 'react';
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostConnections } from '../../plugins/host/connections';
import type { HostConnection } from '../../plugins/host/connections/types';
import type { HostPageDefinition, HostPageProps } from '../../plugins/host/hostPages';
import { pageMemoryOf } from '../pageMemory';
import type { TabsStore } from '../../shell';
import { makeNotices, manualClock as noticesClock, type Fixture } from '../core/notices/testing';
import { NoticesProvider } from '../notices/context';
import { createNoticesAnnouncer } from '../notices/host';
import { installPopover, teardown } from '../notices/testing';
import type {
  WireCredential,
  WireDeclarations,
  WireIssuer,
  WireStatus,
  WireSuggestion,
} from './core/types';
import { revocationsOf } from './core/read';
import { localOf } from './core/text';
import { createCredentialsPage } from './CredentialsPage';
import { ResetDialog } from './ResetDialog';
import { warningOf } from './core/formats';
import { COALESCE_MS, WAIT_MS } from './store';
import {
  bound,
  connection,
  createTwin,
  ENGINE_LOGIN,
  fakeConnections,
  filled,
  FILLED_CONNECTIONS,
  issued,
  manualClock,
  refusal,
  revocation,
  revoking,
  storeError,
  stored,
  unusable,
  USABLE,
  withLease,
  type FakeConnections,
  type ManualClock,
  type Twin,
  type World,
} from './testing';
import type * as Formats from './core/formats';

// The checks of the formats are the real ones, wrapped so that a test can count how often the page asks them.
vi.mock('./core/formats', async (importOriginal) => {
  const actual = await importOriginal<typeof Formats>();
  return { ...actual, warningOf: vi.fn(actual.warningOf) };
});

// The Credentials page over the in-memory service: what it draws for each state of the store and of a credential, what a person can do on it (choose a row, search, filter, sort, read again, stop waiting) and what it never does. It is the host's list page
// with this page's columns and filters, a quick-view panel for the detail, and one centred panel in place of the list when there is no list to draw. jsdom lays nothing out, so the table's region gets the size a browser would give it.

Object.defineProperty(HTMLElement.prototype, 'clientHeight', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 600 : 0;
  },
});
Object.defineProperty(HTMLElement.prototype, 'clientWidth', {
  configurable: true,
  get: function get(this: HTMLElement) {
    return this.getAttribute('role') === 'region' ? 820 : 0;
  },
});

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);
/** An instant as this machine's clock says it: `2026-11-14 12:03`. */
const clock = (instant: string): string => {
  const at = new Date(instant);
  const two = (part: number): string => String(part).padStart(2, '0');
  return `${at.getFullYear()}-${two(at.getMonth() + 1)}-${two(at.getDate())} ${two(at.getHours())}:${two(at.getMinutes())}`;
};

beforeAll(() => {
  installPopover();
  // jsdom has no `showModal` or `close`, which the reset dialog's sheet uses: stand-ins that set and remove the attribute, as the markup would. Local to this file; the dialog's own behaviour (the top layer, Tab wrapping, Escape) is proven in a real engine by the page's probe.
  const proto = HTMLDialogElement.prototype as unknown as {
    showModal?: () => void;
    close?: () => void;
  };
  proto.showModal ??= function showModal(this: HTMLDialogElement) {
    this.setAttribute('open', '');
  };

  proto.close ??= function close(this: HTMLDialogElement) {
    this.removeAttribute('open');
  };
});
afterAll(teardown);

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(NOW);
  tabs = stubTabs();
});

afterEach(() => {
  plugins = emptyPlugins;
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** The tab's memory as the page keeps it (`pageMemoryOf`), held by the stub: what the page writes is what it reads and what it follows. A new one for each test. */
function stubTabs(): TabsStore {
  let pageState: unknown;
  const listeners = new Set<() => void>();
  return {
    getSnapshot: () => ({}),
    subscribe: (listener: () => void) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    selectors: { tab: () => ({ pageState }) },
    setPageState: (_tab: string, value: unknown) => {
      pageState = value;
      for (const listener of listeners) {
        listener();
      }

      return true;
    },
  } as unknown as TabsStore;
}

let tabs: TabsStore = stubTabs();
type PluginSource = HostPageProps['plugins'];

/** The window's plugin store as the page reads it: no plugin, in a snapshot that stays the same (the store's own does: a read that is new each time is an update that never ends). */
const NO_PLUGINS: readonly never[] = [];
const emptyPlugins = {
  getSnapshot: () => NO_PLUGINS,
  subscribe: () => () => undefined,
} as unknown as PluginSource;
let plugins: PluginSource = emptyPlugins;

function props(
  listed: readonly HostConnection[],
  connections: FakeConnections = fakeConnections(listed),
): HostPageProps {
  return {
    tabs,
    tabId: 't1',
    plugins,
    onRetry: vi.fn(),
    openPlugin: vi.fn(),
    connections: {
      store: connections.source,
      recents: undefined,
      actions: undefined,
    } as unknown as HostConnections,
  };
}

/** Lets every call that can finish finish: microtasks only, and a call that is held stays pending. */
async function flush(): Promise<void> {
  await act(async () => {
    for (let turn = 0; turn < 200; turn += 1) {
      await Promise.resolve();
    }
  });
}

type Drawn = {
  readonly twin: Twin;
  readonly clock: ManualClock;
  readonly view: RenderResult;
  readonly connections: FakeConnections;
  readonly notices: Fixture;
  readonly page: HostPageDefinition;
};

async function drawn(
  world: World = filled(NOW),
  listed = FILLED_CONNECTIONS,
  wrap: (page: ReactElement) => ReactElement = (page) => page,
  ready = true,
  before?: (twin: Twin) => void,
): Promise<Drawn> {
  const twin = createTwin(world);
  before?.(twin);
  const timers = manualClock();
  const connections = fakeConnections(listed);
  const page = createCredentialsPage({ client: twin.client, schedule: timers.schedule });
  const notices = makeNotices({}, noticesClock());
  const bindings = { store: notices.store, announcer: createNoticesAnnouncer() };
  const view = render(
    <NoticesProvider notices={bindings}>
      <MenuHost>
        <HoverCardHost />
        <TooltipHost />
        {wrap(<page.Page {...props(listed, connections)} />)}
      </MenuHost>
    </NoticesProvider>,
  );
  if (ready) {
    await flush();
  }

  return { twin, clock: timers, view, connections, notices, page };
}

/** What the window told in short, as the shell's notices hold it: the severity, the title and the second line of each toast. */
const told = (notices: Fixture): string[] =>
  notices.store
    .getSnapshot()
    .toasts.items.map(
      (item) => `${item.record?.severity} ${item.record?.title}: ${item.record?.text}`,
    );

const tableOf = () => screen.getByRole('region', { name: 'Credentials' });
const detailOf = () => screen.getByRole('complementary', { name: 'Credential details' });
const detailButtons = () =>
  within(tableOf()).queryAllByRole('button', { name: /^Show details of / });
const labelOf = (button: HTMLElement) =>
  (button.getAttribute('aria-label') ?? '').replace('Show details of ', '');
const labels = () => detailButtons().map(labelOf);

/** Read several rows from one render without recomputing every button's accessible name for each assertion. */
function rowsOfTable(buttons = detailButtons()) {
  const rows = new Map<string, HTMLElement>();
  for (const button of buttons) {
    const name = labelOf(button);
    expect(button).toHaveAccessibleName(`Show details of ${name}`);
    expect(rows.has(name), `Duplicate details button for ${name}`).toBe(false);
    rows.set(name, button.closest<HTMLElement>('tr')!);
  }

  return (name: string) => {
    const row = rows.get(name);
    if (!row) {
      throw new Error(`No row for ${name}.`);
    }

    return within(row);
  };
}

const rowOf = (name: string) =>
  within(tableOf())
    .getByRole('button', { name: `Show details of ${name}` })
    .closest<HTMLElement>('tr')!;
const press = (name: string | RegExp) => {
  fireEvent.click(screen.getByRole('button', { name }));
};

const panelOf = () => document.querySelector<HTMLElement>('[data-cu-part="state"]');
const search = () => screen.getByRole('searchbox', { name: 'Search Credentials' });
const lookFor = (text: string) => {
  fireEvent.change(search(), { target: { value: text } });
  fireEvent.keyDown(search(), { key: 'Enter' });
};

describe('a store with entered and issued credentials', () => {
  it('lists every credential of every plugin that offers credentials, with its type, plugin, kind, state and the connections that use it, by name', async () => {
    await drawn();
    const buttons = detailButtons();
    expect(buttons).toHaveLength(16);
    const row = rowsOfTable(buttons);
    const ciToken = row('ci-token');
    expect(ciToken.getByText('Bearer token')).toBeInTheDocument();
    expect(ciToken.getByText('Atlas Deploy')).toBeInTheDocument();
    expect(ciToken.getByText('Entered')).toBeInTheDocument();
    expect(ciToken.getByText('Ready')).toBeInTheDocument();
    expect(ciToken.getByText('2 connections')).toBeInTheDocument();
    const login = row('dev-login');
    expect(login.getByText('Username and password')).toBeInTheDocument();
    expect(login.getByText('Not used')).toBeInTheDocument();
    const registry = row('registry key');
    expect(registry.getByText('Borealis Registry')).toBeInTheDocument();
    expect(registry.getByText('Main registry')).toBeInTheDocument();
    expect(screen.getByText('16 Credentials')).toBeInTheDocument();
  });

  it('keeps retained lease words still after reconnect until the rows have been refreshed', async () => {
    const { twin, clock } = await drawn();
    press('Show details of build token');
    const motion = (region: HTMLElement) => region.querySelectorAll('[data-ov-icon-motion="spin"]');
    expect(motion(rowOf('build token'))).toHaveLength(1);
    expect(motion(detailOf())).toHaveLength(2);
    await act(async () => {
      twin.emitReconnect();
      clock.fire(COALESCE_MS);
    });
    await flush();
    expect(rowOf('build token')).toHaveTextContent('Renewing');
    expect(rowOf('preview token')).toHaveTextContent('Requesting');
    expect(detailOf()).toHaveTextContent('Renewing');
    expect(motion(tableOf())).toHaveLength(0);
    expect(motion(detailOf())).toHaveLength(0);
    press('Refresh Credentials');
    await flush();
    expect(motion(rowOf('preview token'))).toHaveLength(1);
    expect(motion(detailOf())).toHaveLength(2);
  });

  it('opens in the order of the names, the first row in the detail', async () => {
    await drawn();
    expect(labels().slice(0, 4)).toEqual([
      'archive token',
      'audit token',
      'build token',
      'ci-token',
    ]);
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'archive token' }),
    ).toBeInTheDocument();
  });

  it("says each state of a lease in the host's word, with the time it ends where one is served", async () => {
    await drawn();
    const states: ReadonlyArray<readonly [string, string]> = [
      ['deploy token', 'Active'],
      ['build token', 'Renewing'],
      ['nightly job', 'Idle'],
      ['preview token', 'Requesting'],
      ['audit token', 'Expired'],
      ['release token', 'Needs attention'],
      ['archive token', 'Issuer unavailable'],
    ];
    const row = rowsOfTable();
    for (const [label, word] of states) {
      const lease = row(label);
      expect(lease.getByText(word)).toBeInTheDocument();
      expect(lease.getByText('Issued')).toBeInTheDocument();
    }

    expect(row('deploy token').getByText('in 42m')).toBeInTheDocument();
    expect(row('build token').getByText('in 7m')).toBeInTheDocument();
    // The word is the host's: a lease whose time has passed keeps its word and says how long ago it ended.
    expect(row('audit token').getByText('3m ago')).toBeInTheDocument();
    expect(row('nightly job').queryByText(/ago|in \d/)).toBeNull();
  });

  it('says a record the host cannot read, one that fails authentication, a binding whose credential is gone and a damaged record of bindings, as rows of their own, with only what is known', async () => {
    await drawn();
    const row = rowsOfTable();
    const unreadable = row('Unreadable credential');
    expect(unreadable.getByText('cr-record-unreadable')).toBeInTheDocument();
    expect(unreadable.getByText('Unreadable')).toBeInTheDocument();
    const damaged = row('Damaged credential');
    expect(damaged.getByText('cr-record-damaged')).toBeInTheDocument();
    expect(damaged.getByText('Sandbox')).toBeInTheDocument();
    const missing = row('Missing credential');
    expect(missing.getByText('Missing')).toBeInTheDocument();
    expect(missing.getByText('cr-removed')).toBeInTheDocument();
    expect(missing.getByText('Unlisted connection')).toBeInTheDocument();
    expect(row('Damaged binding record').getByText('Sandbox')).toBeInTheDocument();
  });

  it('never draws the key of a connection, in the table or in the detail', async () => {
    await drawn();
    expect(document.body.textContent).not.toContain('legacy');
    expect(document.body.textContent).not.toContain('production');
  });

  it('shows another credential in the detail when its control is pressed or its row is clicked, and says which control is pressed', async () => {
    await drawn();
    press('Show details of registry key');
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'registry key' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show details of registry key' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    expect(screen.getByRole('button', { name: 'Show details of ci-token' })).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    fireEvent.click(within(rowOf('dev-login')).getByText('Atlas Deploy'));
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'dev-login' }),
    ).toBeInTheDocument();
  });

  it('closes the detail on Close, and shows a short line to choose one, until another is chosen', async () => {
    await drawn();
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Close' }));
    expect(within(detailOf()).getByText('Select a credential')).toBeInTheDocument();
    press('Show details of ci-token');
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'ci-token' }),
    ).toBeInTheDocument();
  });
});

describe('the detail', () => {
  it('says what an entered credential is, where it is from, its state and its connections by name and state, and no more', async () => {
    await drawn();
    press('Show details of ci-token');
    const detail = within(detailOf());
    expect(detail.getByText('Ready')).toBeInTheDocument();
    expect(detail.getByText('Bearer token')).toBeInTheDocument();
    for (const [label, value] of [
      ['Plugin', 'Atlas Deploy'],
      ['Kind', 'Entered'],
      ['Id', 'cr-ci-token'],
      ['Revision', '3'],
    ]) {
      expect(detail.getByText(label, { selector: 'dt' }).nextElementSibling?.textContent).toBe(
        value,
      );
    }

    const created = detail.getByText('Created', { selector: 'dt' }).nextElementSibling;
    // The person's own clock, with the instant in UTC in the tooltip.
    expect(created?.textContent).toBe(clock('2026-11-20T08:00:00Z'));
    expect(created?.firstElementChild).toHaveAttribute('data-ov-tip', '2026-11-20 08:00 UTC');
    // The tip shows on focus, so the time takes it.
    expect(created?.firstElementChild).toHaveAttribute('tabindex', '0');
    const used = within(detail.getByRole('list', { name: 'What uses this credential' }));
    expect(used.getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'ProductionConnected \u00b7 Slot api',
      'StagingDisconnected \u00b7 Slot api',
    ]);
    expect(detail.queryByText('Lease')).toBeNull();
  });

  it('says where the lease of an issued credential stands: its state, when it ends and the exact instant, the issuer, the candidate and the longest lease', async () => {
    await drawn();
    press('Show details of deploy token');
    const lease = within(detailOf())
      .getByRole('heading', { level: 3, name: 'Lease' })
      .closest<HTMLElement>('[data-cu-part="lease"]')!;
    const row = (label: string) =>
      within(lease).getByText(label, { selector: 'dt' }).nextElementSibling?.textContent;
    expect(row('State')).toBe('Active');
    expect(row('Expires')).toBe(`in 42m ${clock('2026-12-07T10:42:00Z')}`);
    expect(row('Issuer')).toBe('Delta Vault · tokens');
    expect(row('Candidate')).toBe('renewable');
    expect(row('Longest lease')).toBe('1 hour (host default)');
  });

  it('says in one line what stopped an issued credential, naming the input, and how the last attempt failed in a word', async () => {
    await drawn();
    press('Show details of release token');
    const detail = within(detailOf());
    expect(
      detail.getByText('Input \u201clogin\u201d was deleted. Make a new issued credential.'),
    ).toBeInTheDocument();
    expect(
      detail.getByText('Last failure', { selector: 'dt' }).nextElementSibling?.textContent,
    ).toBe('Input deleted');
  });

  it('names the credential an input failure is about, and says what helps, though the lease is still being asked for', async () => {
    await drawn();
    press('Show details of preview token');
    const detail = within(detailOf());
    expect(
      detail.getByText('\u201cvault login\u201d was rejected. Replace it.'),
    ).toBeInTheDocument();
    expect(
      detail.getByText('Last failure', { selector: 'dt' }).nextElementSibling?.textContent,
    ).toBe("Input can't be used");
    press('Show details of nightly job');
    expect(
      within(detailOf()).getByText(
        'The issuer needs access granted elsewhere. Omniview tries again.',
      ),
    ).toBeInTheDocument();
  });

  it('says no state, failure or input as Unknown, for any credential of the store', async () => {
    await drawn();
    const buttons = detailButtons();
    const row = rowsOfTable(buttons);
    for (const name of buttons.map(labelOf)) {
      const button = row(name).getByRole('button', { name: `Show details of ${name}` });
      expect(button).toBeInTheDocument();
      fireEvent.click(button);
      expect({ name, unknown: /unknown/i.test(detailOf().textContent ?? '') }).toEqual({
        name,
        unknown: false,
      });
    }
  });

  it('says the id of a credential in one line, cut in its middle, and whole to a reader and a copy', async () => {
    await drawn();
    press('Show details of deploy token');
    const id = within(detailOf()).getByText('Id', { selector: 'dt' }).nextElementSibling!;
    expect(id.textContent).toBe('cr-active');
    expect(id.querySelector('[data-ov-clip]')).not.toBeNull();
    expect(id.textContent).not.toMatch(/\s/);
  });

  it('says a record the host cannot read with its id and one line, and the connections bound to it', async () => {
    await drawn();
    press('Show details of Damaged credential');
    const detail = within(detailOf());
    expect(detail.getByText('The record failed authentication.')).toBeInTheDocument();
    expect(detail.getByText('Id', { selector: 'dt' }).nextElementSibling?.textContent).toBe(
      'cr-record-damaged',
    );
    expect(detail.getByRole('list', { name: 'What uses this credential' })).toHaveTextContent(
      'Sandbox',
    );
  });

  it('says a binding whose credential is gone', async () => {
    await drawn();
    press('Show details of Missing credential');
    expect(within(detailOf()).getByText('The credential was deleted.')).toBeInTheDocument();
    expect(
      within(detailOf()).getByText('Plugin', { selector: 'dt' }).nextElementSibling?.textContent,
    ).toBe('Atlas Deploy');
  });
});

describe('the chain: an issued credential and the credentials it reads', () => {
  it('shows the credential an issued one reads in its detail, by name and state and the input it fills, and chooses it', async () => {
    await drawn();
    press('Show details of deploy token');
    const inputs = within(detailOf()).getByRole('list', {
      name: 'Credentials this credential reads',
    });
    expect(
      within(inputs)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['vault loginNeeds attention \u00b7 Input login']);
    expect(
      within(detailOf())
        .getByRole('heading', { level: 3, name: 'Inputs' })
        .closest('[data-cu-part="inputs"]')
        ?.querySelector('[data-ov-part="count-box"]'),
    ).toHaveTextContent('1');
    fireEvent.click(within(inputs).getByRole('button'));
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'vault login' }),
    ).toBeInTheDocument();
    expect(
      within(detailOf()).getByText('Plugin', { selector: 'dt' }).nextElementSibling?.textContent,
    ).toBe('Delta Vault');
  });

  it('shows the issued credentials that read a credential in its Used by, by name and state, and chooses one', async () => {
    await drawn();
    press('Show details of vault login');
    const detail = within(detailOf());
    const used = detail.getByRole('list', { name: 'What uses this credential' });
    expect(
      within(used)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual([
      'build tokenRenewing \u00b7 Input login',
      'deploy tokenActive \u00b7 Input login',
      'preview tokenRequesting \u00b7 Input login',
    ]);
    expect(
      detail
        .getByRole('heading', { level: 3, name: 'Used by' })
        .closest('[data-cu-part="used-by"]')
        ?.querySelector('[data-ov-part="count-box"]'),
    ).toHaveTextContent('3');
    expect(detail.getByText('Its target rejected it. Replace it.')).toBeInTheDocument();
    fireEvent.click(within(used).getByRole('button', { name: /^deploy token/ }));
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'deploy token' }),
    ).toBeInTheDocument();
  });

  it('says an input whose credential is gone as a missing credential, which is not a row to choose', async () => {
    await drawn();
    press('Show details of release token');
    const inputs = within(detailOf()).getByRole('list', {
      name: 'Credentials this credential reads',
    });
    expect(
      within(inputs)
        .getAllByRole('listitem')
        .map((item) => item.textContent),
    ).toEqual(['Missing credentialMissing \u00b7 Input login']);
    expect(within(inputs).queryByRole('button')).toBeNull();
  });

  it('has no Inputs section for a credential that was entered, nor for an issued one whose issuer declares no input', async () => {
    await drawn();
    press('Show details of ci-token');
    expect(within(detailOf()).queryByRole('heading', { level: 3, name: 'Inputs' })).toBeNull();
    press('Show details of audit token');
    expect(within(detailOf()).queryByRole('heading', { level: 3, name: 'Inputs' })).toBeNull();
  });

  it('says in the table what reads a credential: a number of recipes, beside the connections that use it', async () => {
    await drawn();
    const row = rowsOfTable();
    expect(row('vault login').getByText('3 recipes')).toBeInTheDocument();
    expect(row('deploy token').getByText('Production')).toBeInTheDocument();
    expect(row('ci-token').getByText('2 connections')).toBeInTheDocument();
  });

  it('counts a credential that issued credentials read as in use', async () => {
    await drawn();
    press('Add filter');
    fireEvent.click(
      document.querySelector<HTMLButtonElement>('button[data-ov-filter-section="use"]')!,
    );
    act(() => {
      vi.advanceTimersByTime(20);
    });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Not used' }));
    expect(labels()).not.toContain('vault login');
    expect(labels()).toContain('dev-login');
  });

  it('shows what a hidden page missed and what the window tells it: the connections are read when the page is shown and when Refresh is pressed, and their state follows the window as it changes', async () => {
    const { connections } = await drawn();
    expect(connections.reads()).toBe(1);
    press('Show details of ci-token');
    expect(
      within(detailOf()).getByRole('list', { name: 'What uses this credential' }),
    ).toHaveTextContent('ProductionConnected');
    act(() => {
      connections.set(
        FILLED_CONNECTIONS.map((entry) =>
          entry.key === 'production'
            ? connection('atlas', 'production', 'Production', 'unauthorized')
            : entry,
        ),
      );
    });
    expect(
      within(detailOf()).getByRole('list', { name: 'What uses this credential' }),
    ).toHaveTextContent('ProductionNeeds sign-in');
    expect(connections.reads()).toBe(1);
    press('Refresh Credentials');
    await flush();
    expect(connections.reads()).toBe(2);
  });
});

describe("searching, filtering and sorting, as the plugins' resource lists do", () => {
  it('keeps the pinned credential fields inside the filter inspector until applied', async () => {
    await drawn();
    const bar = screen.getByRole('group', { name: 'Search and filter Credentials' });
    expect(within(bar).getByRole('searchbox', { name: 'Search Credentials' })).toBeInTheDocument();
    press('Add filter');
    const inspector = within(screen.getByRole('dialog', { name: 'Filter fields' }));
    for (const name of ['State', 'Kind', 'Plugin']) {
      expect(within(bar).queryByRole('button', { name })).toBeNull();
      expect(inspector.getByRole('button', { name })).toBeVisible();
    }
  });

  it('searches what a person can read in a row: the label, the plugin, the type and the connections, and says when nothing matches', async () => {
    await drawn();
    lookFor('borealis');
    expect(labels()).toEqual(['registry key']);
    lookFor('sandbox');
    expect(labels()).toEqual(['Damaged binding record', 'Damaged credential']);
    lookFor('x.509');
    expect(labels()).toEqual(['mesh client certificate']);
    // The issued credentials that read a credential, and the credential an issued one reads, are found by each other's names.
    lookFor('vault login');
    expect(labels()).toEqual(['build token', 'deploy token', 'preview token', 'vault login']);
    lookFor('zzz');
    expect(labels()).toEqual([]);
    expect(screen.getByText('No Credentials match')).toBeInTheDocument();
    lookFor('');
    expect(labels()).toHaveLength(16);
  });

  it('filters by a choice in the Add filter panel, and says the count of what is shown', async () => {
    await drawn();
    press('Add filter');
    fireEvent.click(
      document.querySelector<HTMLButtonElement>('button[data-ov-filter-section="kind"]')!,
    );
    act(() => {
      vi.advanceTimersByTime(20);
    });
    fireEvent.click(screen.getByRole('checkbox', { name: 'Issued' }));
    expect(labels()).toEqual([
      'archive token',
      'audit token',
      'build token',
      'deploy token',
      'nightly job',
      'preview token',
      'release token',
    ]);
    expect(screen.getByText('7 of 16 Credentials')).toBeInTheDocument();
  });

  it('sorts a column when its header is pressed, and turns it round when it is pressed again', async () => {
    await drawn();
    // The list opens by name, ascending: the first press on the column turns it round, and the next turns it back.
    press('Name');
    expect(labels().slice(0, 2)).toEqual(['vault login', 'Unreadable credential']);
    press('Name');
    expect(labels().slice(0, 2)).toEqual(['archive token', 'audit token']);
    press('Used by');
    expect(labels()[0]).toBe('archive token');
    press('Updated');
    expect(labels()[0]).toBe('dev-login');
  });
});

describe('a store that cannot be used', () => {
  it('says a locked keychain as one centred panel in place of the list, with the action that can help, and takes the detail away', async () => {
    await drawn({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    const panel = panelOf()!;
    expect(panel).toHaveAttribute('data-cu-state', 'store');
    expect(panel).toHaveTextContent('Keychain lockedUnlock it, then try again.Try again');
    expect(
      within(panel)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Try again']);
    expect(screen.queryByRole('region', { name: 'Credentials' })).toBeNull();
    expect(screen.queryByRole('complementary', { name: 'Credential details' })).toBeNull();
    expect(screen.queryByRole('searchbox')).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh Credentials' })).toBeInTheDocument();
  });

  it('says a store that only a person ends as an error panel whose one action is the reset, and a build with no keychain as information with the same', async () => {
    await drawn({ ...filled(NOW), status: unusable('key-missing', 'user') });
    expect(panelOf()).toHaveTextContent(
      "Key missingThe stored credentials can't be unlocked.Reset store",
    );
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'error');
    expect(
      within(panelOf()!)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Reset store']);
    cleanup();
    await drawn({ ...filled(NOW), status: unusable('no-custody', 'user') });
    expect(panelOf()).toHaveTextContent("No keychainThis build can't keep credentials.Reset store");
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'info');
    expect(
      within(panelOf()!)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['Reset store']);
  });

  it('says a panel in a title and one short line, and points at no other text', async () => {
    for (const reason of ['custody-locked', 'damaged', 'io', 'unsupported-version']) {
      await drawn({
        ...filled(NOW),
        status: unusable(reason, reason === 'custody-locked' || reason === 'io' ? 'retry' : 'user'),
      });
      const text = panelOf()!.textContent ?? '';
      expect(text.length).toBeLessThan(80);
      expect(text).not.toMatch(/above|below|message|see /i);
      cleanup();
    }
  });

  it('tries a locked store when a person presses Try again, which reads the lists, and shows the list when the keychain was unlocked', async () => {
    const { twin } = await drawn({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    expect(twin.calls.filter((call) => call.name === 'credentials')).toEqual([]);
    twin.set({ status: USABLE });
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(
      twin.calls.filter((call) => call.name === 'credentials').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'cirrus', 'delta-vault']);
    expect(panelOf()).toBeNull();
    expect(labels()).toHaveLength(16);
  });

  it('reads the lists again when the host says the store became usable, and the list takes the place of the panel', async () => {
    const { twin, clock: timers } = await drawn({
      ...filled(NOW),
      status: unusable('custody-locked', 'retry'),
    });
    twin.set({ status: USABLE });
    await act(async () => {
      twin.emit({ kind: 'status', status: USABLE });
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(panelOf()).toBeNull();
    expect(labels()).toHaveLength(16);
  });

  it('puts the panel in place of a list that was drawn when the host says the store became unusable', async () => {
    const { twin } = await drawn();
    expect(labels()).toHaveLength(16);
    const status: WireStatus = unusable('damaged', 'user');
    await act(async () => {
      twin.emit({ kind: 'status', status });
    });
    expect(panelOf()).toHaveTextContent('Store damaged');
    expect(screen.queryByRole('region', { name: 'Credentials' })).toBeNull();
  });
});

describe('the states with nothing to list', () => {
  it('says no plugin offers credentials when none declares the capability', async () => {
    await drawn({ status: USABLE, plugins: [], credentials: {}, bindings: {} });
    expect(panelOf()).toHaveTextContent(
      'No credential pluginsPlugins that keep credentials appear here.',
    );
    expect(within(panelOf()!).queryAllByRole('button')).toEqual([]);
  });

  it('says there are no credentials yet when plugins offer them and none is stored', async () => {
    await drawn({
      status: USABLE,
      plugins: [{ id: 'atlas', name: 'Atlas Deploy', running: true }],
      credentials: { atlas: [] },
      bindings: { atlas: [] },
    });
    expect(panelOf()).toHaveTextContent(
      'No credentials yetEntered and issued credentials appear here.',
    );
  });

  // The panel of a store with nothing in it is where the first credential is made, so the header has the commands it has with a list: every button of the page that is not in the panel.
  const EMPTY_STORE: World = {
    status: USABLE,
    plugins: [{ id: 'atlas', name: 'Atlas Deploy', running: true }],
    credentials: { atlas: [] },
    bindings: { atlas: [] },
  };
  const headerOf = (): string[] =>
    screen
      .getAllByRole('button')
      .filter((button) => panelOf()?.contains(button) !== true)
      .map((button) => button.getAttribute('aria-label') ?? button.textContent ?? '');

  it('offers the first credential where there is none: New credential in the panel and in the header, with New issued credential and Connections, and either opens the gallery of kinds', async () => {
    await drawn(EMPTY_STORE);
    expect(
      within(panelOf()!)
        .getAllByRole('button')
        .map((button) => button.textContent),
    ).toEqual(['New credential']);
    expect(headerOf()).toEqual([
      'New credential',
      'New issued credential',
      'Connections',
      'Refresh Credentials',
    ]);
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'New credential' }));
    await flush();
    expect(
      within(screen.getByRole('dialog', { name: 'New credential' })).getByRole('radiogroup', {
        name: 'Kind of credential',
      }),
    ).toBeInTheDocument();
    fireEvent.click(
      within(screen.getByRole('dialog', { name: 'New credential' })).getByRole('button', {
        name: 'Cancel',
      }),
    );
    fireEvent.click(
      screen
        .getAllByRole('button', { name: 'New credential' })
        .find((button) => panelOf()?.contains(button) !== true)!,
    );
    await flush();
    expect(
      within(screen.getByRole('dialog', { name: 'New credential' })).getByRole('radiogroup', {
        name: 'Kind of credential',
      }),
    ).toBeInTheDocument();
  });

  it("goes to the connections' side from an empty store, which has the way back and no command to make a credential", async () => {
    await drawn(EMPTY_STORE);
    press('Connections');
    await flush();
    expect(screen.getByRole('region', { name: 'Connections' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'New credential' })).toBeNull();
    press('Credentials');
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'empty');
  });

  it('keeps the commands in the header of a store with no plugin that keeps credentials, and says why a credential cannot be made', async () => {
    await drawn({ status: USABLE, plugins: [], credentials: {}, bindings: {} });
    // A command that cannot be used says why in its description, which is part of what the button reads.
    expect(headerOf()).toEqual([
      expect.stringMatching(/^New credential/),
      expect.stringMatching(/^New issued credential/),
      'Connections',
      'Refresh Credentials',
    ]);
    const create = screen.getByRole('button', { name: 'New credential' });
    expect(create).toHaveAttribute('aria-disabled', 'true');
    expect(create).toHaveAccessibleDescription('No plugin that keeps credentials is running.');
  });

  it.each([
    ['locked', unusable('custody-locked', 'retry')],
    ['damaged', unusable('damaged', 'user')],
    ['without a keychain', unusable('no-custody', 'user')],
  ])(
    'keeps only Refresh in the header of a store that is %s: nothing is made in it',
    async (_name, status) => {
      await drawn({ ...EMPTY_STORE, status });
      expect(headerOf()).toEqual(['Refresh Credentials']);
      expect(screen.queryByRole('button', { name: 'New credential' })).toBeNull();
    },
  );

  it('says the list of plugins could not be read, with the one action that can help', async () => {
    const twin = createTwin({ status: USABLE, plugins: [], credentials: {}, bindings: {} });
    twin.fail('plugins', undefined, new Error('x'));
    const timers = manualClock();
    const page = createCredentialsPage({ client: twin.client, schedule: timers.schedule });
    render(
      <MenuHost>
        <page.Page {...props([])} />
      </MenuHost>,
    );
    await flush();
    expect(panelOf()).toHaveTextContent("Can't list pluginsOmniview did not answer.Try again");
    twin.fail('plugins', undefined, undefined);
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(panelOf()).toHaveTextContent('No credential plugins');
  });

  it("says every plugin that could not be read as one panel, with the host's line for the first", async () => {
    const twin = createTwin(filled(NOW));
    twin.fail(
      'credentials',
      undefined,
      refusal(
        'omniview:resource/timeout',
        'CREDENTIAL_TIMEOUT',
        408,
        'The credential operation took too long. Try again.',
      ),
    );
    const page = createCredentialsPage({ client: twin.client, schedule: manualClock().schedule });
    render(
      <MenuHost>
        <page.Page {...props(FILLED_CONNECTIONS)} />
      </MenuHost>,
    );
    await flush();
    expect(panelOf()).toHaveTextContent(
      "Couldn't read credentialsThe credential operation took too long. Try again.Try again",
    );
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'error');
  });

  it('says a plugin that could not be read, beside others that could, as a row of its own with a Try again that reads that plugin alone', async () => {
    const twin = createTwin(filled(NOW));
    twin.fail(
      'credentials',
      'borealis',
      refusal(
        'omniview:resource/timeout',
        'CREDENTIAL_TIMEOUT',
        408,
        'The credential operation took too long. Try again.',
      ),
    );
    const page = createCredentialsPage({ client: twin.client, schedule: manualClock().schedule });
    render(
      <MenuHost>
        <page.Page {...props(FILLED_CONNECTIONS)} />
      </MenuHost>,
    );
    await flush();
    expect(panelOf()).toBeNull();
    expect(labels()).toHaveLength(16);
    expect(labels()).not.toContain('registry key');
    const problem = rowOf("Couldn't read credentials");
    expect(within(problem).getByText('Borealis Registry')).toBeInTheDocument();
    expect(within(problem).getByText('Failed')).toBeInTheDocument();
    // The detail says why, in the host's line, and asks again too.
    press("Show details of Couldn't read credentials");
    expect(
      within(detailOf()).getByText('The credential operation took too long. Try again.'),
    ).toBeInTheDocument();
    twin.fail('credentials', 'borealis', undefined);
    const before = twin.calls.length;
    fireEvent.click(within(problem).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(twin.calls.slice(before).map((call) => `${call.name}:${call.plugin ?? ''}`)).toEqual([
      'credentials:borealis',
      'bindings:borealis',
    ]);
    expect(labels()).toContain('registry key');
    expect(labels()).not.toContain("Couldn't read credentials");
  });
});

describe('a read that waits', () => {
  it('says the keychain may be asking when a read has been pending for a while, with the way to stop waiting, and says it stopped', async () => {
    const twin = createTwin(filled(NOW));
    twin.hold('credentials', 'atlas');
    const timers = manualClock();
    const page = createCredentialsPage({ client: twin.client, schedule: timers.schedule });
    render(
      <MenuHost>
        <page.Page {...props(FILLED_CONNECTIONS)} />
      </MenuHost>,
    );
    await flush();
    expect(panelOf()).toBeNull();
    await act(async () => {
      timers.fire(WAIT_MS);
    });
    expect(panelOf()).toHaveAttribute('data-cu-state', 'waiting');
    expect(panelOf()).toHaveTextContent(
      'Waiting for the keychainApprove the prompt to go on.Stop waiting',
    );
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Stop waiting' }));
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'stopped');
    expect(panelOf()).toHaveTextContent('Stopped waitingNo credentials were read.Try again');
    expect(twin.pending()).toBe(0);
    expect(timers.pending()).toBe(0);
  });
});

describe('a lease that moves', () => {
  it('shows the new state when the host says the lease moved, and changes nothing before it says so', async () => {
    const { twin, clock: timers } = await drawn();
    expect(within(rowOf('deploy token')).getByText('Active')).toBeInTheDocument();
    // The time passes the expiry: the word stays the host's until the host says another.
    vi.setSystemTime(NOW + 50 * 60_000);
    expect(within(rowOf('deploy token')).getByText('Active')).toBeInTheDocument();
    twin.set(withLease(twin.world(), 'atlas', 'cr-active', { state: 'expired' }));
    await act(async () => {
      twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(within(rowOf('deploy token')).getByText('Expired')).toBeInTheDocument();
  });

  it("counts down to the new end of a lease the host renewed, in the row and in the detail, with no refresh: the host's word moves it, and the clock alone does not", async () => {
    const { twin, clock: timers } = await drawn();
    press('Show details of deploy token');
    const expires = () =>
      within(detailOf()).getByText('Expires', { selector: 'dt' }).nextElementSibling?.textContent;
    expect(expires()).toBe(`in 42m ${clock('2026-12-07T10:42:00Z')}`);
    // A renewal installs a lease that ends later: the window is told that it moved, and nothing else.
    twin.set(
      withLease(twin.world(), 'atlas', 'cr-active', {
        state: 'active',
        expires: new Date(NOW + 90 * 60_000).toISOString(),
      }),
    );
    vi.setSystemTime(NOW + 5 * 60_000);
    expect(expires()).toContain(clock('2026-12-07T10:42:00Z'));
    await act(async () => {
      twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(expires()).toContain(clock('2026-12-07T11:30:00Z'));
    expect(expires()).not.toContain(clock('2026-12-07T10:42:00Z'));
    expect(within(rowOf('deploy token')).queryByText('in 42m')).toBeNull();
  });

  it('reads once when the window is shown again, and counts down to a renewal it was never told of; a focus, and a window that is hidden, read nothing', async () => {
    const { twin, clock: timers } = await drawn();
    press('Show details of deploy token');
    const expires = () =>
      within(detailOf()).getByText('Expires', { selector: 'dt' }).nextElementSibling?.textContent;
    // What the page reads when it is shown, but the list of plugins and what they declare (asked once): the status, then each plugin.
    const shown = twin.calls
      .filter((call) => !['plugins', 'declarations', 'issuers'].includes(call.name))
      .map((call) => call.name);
    expect(expires()).toBe(`in 42m ${clock('2026-12-07T10:42:00Z')}`);
    // The window was hidden, and what the host said of the renewal was never heard: the service holds the lease that ends later, and nothing told the page.
    twin.set(
      withLease(twin.world(), 'atlas', 'cr-active', {
        state: 'active',
        expires: new Date(NOW + 90 * 60_000).toISOString(),
      }),
    );
    const before = twin.calls.length;
    await act(async () => {
      window.dispatchEvent(new Event('focus'));
      window.dispatchEvent(new Event('blur'));
      visibility('hidden');
      document.dispatchEvent(new Event('visibilitychange'));
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(twin.calls.length).toBe(before);
    expect(expires()).toContain(clock('2026-12-07T10:42:00Z'));
    visibility('visible');
    await act(async () => {
      document.dispatchEvent(new Event('visibilitychange'));
      document.dispatchEvent(new Event('visibilitychange'));
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(twin.calls.slice(before).map((call) => call.name)).toEqual(shown);
    expect(expires()).toContain(clock('2026-12-07T11:30:00Z'));
  });
});

/** The document's visibility as a window sets it when it is hidden or shown again (jsdom has no window to hide). */
const visibility = (state: 'visible' | 'hidden'): void => {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
};

afterEach(() => {
  Reflect.deleteProperty(document, 'visibilityState');
});

describe('what the page holds while it is hidden', () => {
  it('listens to nothing while a page is hidden, as the page host hides one, and reads again when it is shown', async () => {
    const twin = createTwin(filled(NOW));
    const timers = manualClock();
    const page = createCredentialsPage({ client: twin.client, schedule: timers.schedule });
    const element = (mode: 'visible' | 'hidden') => (
      <MenuHost>
        <Activity mode={mode}>
          <page.Page {...props(FILLED_CONNECTIONS)} />
        </Activity>
      </MenuHost>
    );
    const view = render(element('visible'));
    await flush();
    expect(labels()).toHaveLength(16);
    expect(twin.listeners()).toEqual({ events: 1, inventory: 1, reconnect: 1 });
    view.rerender(element('hidden'));
    expect(twin.listeners()).toEqual({ events: 0, inventory: 0, reconnect: 0 });
    expect(timers.pending()).toBe(0);
    const before = twin.calls.length;
    view.rerender(element('visible'));
    await flush();
    expect(twin.listeners()).toEqual({ events: 1, inventory: 1, reconnect: 1 });
    expect(twin.calls.length).toBeGreaterThan(before);
  });

  it('listens to nothing once it is gone', async () => {
    const { twin, view } = await drawn();
    view.unmount();
    expect(twin.listeners()).toEqual({ events: 0, inventory: 0, reconnect: 0 });
  });
});

describe('the Used by of a credential that recipes read', () => {
  it('counts each recipe once, though one reads the credential through two inputs, and still shows both inputs in the detail', async () => {
    const world: World = {
      status: USABLE,
      plugins: [
        { id: 'atlas', name: 'Atlas Deploy', running: true },
        { id: 'delta-vault', name: 'Delta Vault', running: true },
      ],
      credentials: {
        atlas: [
          issued({
            id: 'cr-recipe',
            label: 'nightly job',
            inputs: { login: 'cr-login', backup: 'cr-login' },
          }),
        ],
        'delta-vault': [stored({ id: 'cr-login', label: 'vault login' })],
      },
      bindings: { atlas: [], 'delta-vault': [] },
    };
    await drawn(world);
    const login = rowOf('vault login');
    expect(login).toHaveTextContent('1 recipe');
    expect(login).not.toHaveTextContent('2 recipes');
    press('Show details of vault login');
    expect(
      within(detailOf()).getByRole('list', { name: 'What uses this credential' }),
    ).toHaveTextContent('Input backup');
  });

  it("says beside a connection's own state, in the host's meaning, that the lease of the recipe it uses ended or was never made, and makes no verdict of the two", async () => {
    const world = filled(NOW);
    const atlas = (world.bindings.atlas ?? []).filter(
      (entry) => !(entry.connection === 'production' && entry.slot === 'deploy'),
    );
    await drawn({
      ...world,
      bindings: {
        ...world.bindings,
        atlas: [
          ...atlas,
          bound('production', 'deploy', 'cr-expired'),
          bound('staging', 'deploy', 'cr-idle'),
          bound('production', 'api', 'cr-active'),
        ],
      },
    });
    const used = () => within(detailOf()).getByRole('list', { name: 'What uses this credential' });
    press('Show details of audit token');
    expect(used()).toHaveTextContent('ProductionConnected · Lease ended · Slot deploy');
    expect(used()).not.toHaveTextContent("Can't authenticate");
    press('Show details of nightly job');
    expect(used()).toHaveTextContent('StagingDisconnected · No lease · Slot deploy');
    press('Show details of deploy token');
    expect(used()).toHaveTextContent('ProductionConnected · Slot api');
    expect(used()).not.toHaveTextContent('Lease');
  });
});

describe('the keyboard', () => {
  it('reaches Refresh, the filter bar, the table and one control for each row as Tab stops, and chooses a row with Enter and with Space on its control', async () => {
    // The user-event library waits on a timer of its own between keys, which a faked clock never fires.
    vi.useRealTimers();
    await drawn();
    const user = userEvent.setup();
    const stops: string[] = [];
    for (let press_ = 0; press_ < 20; press_ += 1) {
      await user.tab();
      const focused = document.activeElement as HTMLElement;
      stops.push(
        focused.getAttribute('aria-label') ??
          focused.textContent?.replace(/\s+/g, ' ').trim().slice(0, 40) ??
          '',
      );
    }

    // No unapplied field adds a tab stop between the closed inspector and the table.
    expect(stops.slice(0, 8)).toEqual([
      'New credential',
      'New issued credential',
      'Connections',
      'Refresh Credentials',
      'Search Credentials',
      'Add filter',
      'Credentials',
      'Name',
    ]);
    expect(stops).toContain('Show details of archive token');
    const control = within(rowOf('dev-login')).getByRole('button', {
      name: 'Show details of dev-login',
    });
    control.focus();
    await user.keyboard('{Enter}');
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'dev-login' }),
    ).toBeInTheDocument();
    within(rowOf('ci-token')).getByRole('button', { name: 'Show details of ci-token' }).focus();
    await user.keyboard(' ');
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'ci-token' }),
    ).toBeInTheDocument();
  });
});

describe('what the page never does', () => {
  it("draws no control that changes a credential or a binding but the page's own: New credential, New issued credential and Connections in the header, Bind, Ask again, Replace values, Rename credential and Delete in the detail, and Change and Clear on the line of a connection that uses the credential, each of which asks first", async () => {
    await drawn();
    const names = screen
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label') ?? button.textContent ?? '');
    const allowed =
      /^(New credential|Refresh Credentials|Add filter|State|Kind|Plugin|Name|Used by|Updated|Show details of .+|Close|New issued credential|Connections|Bind|Ask again|Replace values|Rename credential|Delete|(Change|Clear) .+)$/;
    expect(names.filter((name) => !allowed.test(name))).toEqual([]);
    expect(screen.queryAllByRole('menuitem')).toEqual([]);
  });

  it('reads no more than the status, the plugins, what they declare, the lists and the leases that are revoked, and calls the reset only for a person who confirmed it', async () => {
    const { twin } = await drawn();
    expect([...new Set(twin.calls.map((call) => call.name))].sort()).toEqual([
      'bindings',
      'credentials',
      'declarations',
      'issuers',
      'plugins',
      'revocations',
      'status',
    ]);
  });
});

const PHRASE = 'erase credentials';
const dialogOf = (): HTMLElement => screen.getByRole('dialog', { name: 'Reset credential store' });
const phraseField = (): HTMLElement =>
  within(dialogOf()).getByRole('textbox', { name: `Type ${PHRASE} to confirm` });
const type = (text: string): void => {
  fireEvent.change(phraseField(), { target: { value: text } });
};

const resetCalls = (twin: Twin): number =>
  twin.calls.filter((call) => call.name === 'reset').length;
const damaged = (): World => ({ ...filled(NOW), status: unusable('damaged', 'user') });

/** The dialog's confirm command: it stays focusable and says why it does nothing (`aria-disabled`), as the kit's commands do. */
const confirmOf = (): HTMLElement => within(dialogOf()).getByRole('button', { name: 'Reset' });

describe('resetting the credential store', () => {
  it('is offered for exactly the states that only a reset ends, a build with no keychain included, and for no other', async () => {
    const offered: Array<[string, 'retry' | 'user']> = [
      ['key-missing', 'user'],
      ['kind-mismatch', 'user'],
      ['damaged', 'user'],
      ['unsupported-version', 'user'],
      ['owed-list-unreadable', 'user'],
      ['no-custody', 'user'],
    ];
    for (const [reason, recovery] of offered) {
      await drawn({ ...filled(NOW), status: unusable(reason, recovery) });
      expect({
        reason,
        buttons: within(panelOf()!)
          .getAllByRole('button')
          .map((button) => button.textContent),
      }).toEqual({ reason, buttons: ['Reset store'] });
      cleanup();
    }

    const refused: Array<[string, 'retry' | 'user']> = [
      ['custody-locked', 'retry'],
      ['no-custody', 'retry'],
      ['io', 'retry'],
      ['unavailable', 'retry'],
    ];
    for (const [reason, recovery] of refused) {
      await drawn({ ...filled(NOW), status: unusable(reason, recovery) });
      expect({
        reason,
        buttons: within(panelOf()!)
          .getAllByRole('button')
          .map((button) => button.textContent),
      }).toEqual({ reason, buttons: ['Try again'] });
      cleanup();
    }

    // A store that can be used has no reset anywhere on the page, whether it holds credentials or none.
    await drawn();
    expect(screen.queryByRole('button', { name: /reset/i })).toBeNull();
    cleanup();
    await drawn({
      status: USABLE,
      plugins: [{ id: 'atlas', name: 'Atlas Deploy', running: true }],
      credentials: { atlas: [] },
      bindings: { atlas: [] },
    });
    expect(screen.queryByRole('button', { name: /reset/i })).toBeNull();
  });

  it('opens a dialog that asks for the phrase, says in one line what it erases, keeps Reset off, and calls nothing by opening', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    const dialog = dialogOf();
    expect(dialog).toHaveTextContent(
      'Erases every stored credential and binding of every plugin on this installation.',
    );
    expect(
      within(dialog)
        .getAllByRole('paragraph')
        .map((line) => line.textContent),
    ).toEqual(['Erases every stored credential and binding of every plugin on this installation.']);
    expect(confirmOf()).toHaveAttribute('aria-disabled', 'true');
    expect(phraseField()).toHaveFocus();
    expect(resetCalls(twin)).toBe(0);
  });

  it('keeps Reset off for any text but the phrase, by the button and by Enter, and calls nothing', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    for (const wrong of [
      '',
      'erase',
      'erase credential',
      'Erase credentials',
      'erase  credentials',
      'reset credentials',
      'erase credentials now',
    ]) {
      type(wrong);
      const reset = confirmOf();
      expect(reset).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(reset);
      fireEvent.keyDown(phraseField(), { key: 'Enter' });
    }

    await flush();
    expect(resetCalls(twin)).toBe(0);
    expect(dialogOf()).toBeInTheDocument();
  });

  it('turns Reset on for the phrase, with the spaces around it left out, and calls the reset once for the button', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(` ${PHRASE} `);
    expect(confirmOf()).not.toHaveAttribute('aria-disabled');
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(1);
  });

  it('confirms with Enter in the field once the phrase matches, and only then', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type('erase');
    fireEvent.keyDown(phraseField(), { key: 'Enter' });
    await flush();
    expect(resetCalls(twin)).toBe(0);
    type(PHRASE);
    fireEvent.keyDown(phraseField(), { key: 'Enter' });
    await flush();
    expect(resetCalls(twin)).toBe(1);
  });

  it('leaves without a call by Cancel, by Close and by Escape, and asks again from the start the next time', async () => {
    const { twin } = await drawn(damaged());
    for (const leave of [
      () => fireEvent.click(within(dialogOf()).getByRole('button', { name: 'Cancel' })),
      () => fireEvent.click(within(dialogOf()).getByRole('button', { name: 'Close' })),
      () => fireEvent(dialogOf(), new Event('cancel', { cancelable: true })),
    ]) {
      fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
      type(PHRASE);
      leave();
      await flush();
      expect(screen.queryByRole('dialog')).toBeNull();
    }

    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    expect(phraseField()).toHaveValue('');
    expect(resetCalls(twin)).toBe(0);
  });

  it('says in the main area, when the host could not revoke a lease before it erased the store, how many and until when they may stay valid', async () => {
    const until = new Date(NOW + 47 * 60_000).toISOString();
    const { twin } = await drawn({
      ...damaged(),
      resetLoss: { unrevoked: 1, unrevokedUntil: until },
    });
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(1);
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'warning');
    expect(panelOf()).toHaveTextContent(
      `Store resetEvery stored credential is erased. 1 lease could not be confirmed revoked before the store was erased, and nothing records it any more. It may stay valid until ${localOf(NOW + 47 * 60_000)} at the latest.`,
    );
  });

  it('keeps the dialog, busy and not dismissable, while the reset runs, and then says in the main area that the store was reset, reading everything again', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    twin.hold('reset');
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(1);
    expect(dialogOf()).toBeInTheDocument();
    expect(within(dialogOf()).queryByRole('button', { name: 'Cancel' })).toBeNull();
    expect(confirmOf()).toHaveAttribute('aria-disabled', 'true');
    expect(within(dialogOf()).queryByRole('textbox')).toBeNull();
    const before = twin.calls.length;
    twin.release('reset');
    await flush();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'info');
    expect(panelOf()).toHaveTextContent('Store resetEvery stored credential is erased.');
    expect(within(panelOf()!).queryAllByRole('button')).toEqual([]);
    // The page read the status again, then the lists: the store is usable and holds nothing.
    expect(twin.calls.slice(before).map((call) => call.name)).toContain('status');
    expect(twin.world().status).toEqual(USABLE);
    expect(screen.queryByRole('region', { name: 'Credentials' })).toBeNull();
  });

  it('says the same for a build with no keychain, whose state a reset does not change, until a person reads again, which shows the state and the reset again', async () => {
    const { twin } = await drawn({ ...filled(NOW), status: unusable('no-custody', 'user') });
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(1);
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Credentials' }));
    await flush();
    expect(panelOf()).toHaveTextContent("No keychainThis build can't keep credentials.Reset store");
  });

  it('says a reset that failed in the main area, with the status read afterwards, and makes it again through the same dialog', async () => {
    const { twin } = await drawn(damaged());
    twin.fail(
      'reset',
      undefined,
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store. The change may or may not have been made: reload the list to check before you try again.',
      ),
    );
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    const before = twin.calls.length;
    fireEvent.click(confirmOf());
    await flush();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'resetFailed');
    expect(panelOf()).toHaveAttribute('data-cu-tone', 'error');
    expect(panelOf()).toHaveTextContent("Couldn't reset the storeYou can try again.Try again");
    expect(twin.calls.slice(before).map((call) => call.name)).toContain('status');
    twin.fail('reset', undefined, undefined);
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Try again' }));
    expect(phraseField()).toHaveValue('');
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(2);
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
  });

  it('closes the dialog when the host says the store can be used again before it is confirmed, and calls nothing', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    await act(async () => {
      twin.emit({ kind: 'status', status: USABLE });
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(resetCalls(twin)).toBe(0);
  });

  it('keeps the dialog, busy, while the reset runs though the host says meanwhile that the store can be used, and goes when it ended', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    twin.hold('reset');
    fireEvent.click(confirmOf());
    await flush();
    await act(async () => {
      twin.emit({ kind: 'status', status: USABLE });
    });
    expect(dialogOf()).toBeInTheDocument();
    expect(confirmOf()).toHaveAttribute('aria-disabled', 'true');
    twin.release('reset');
    await flush();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
  });

  it('offers a reset that failed again though the store now reads as usable, through the same dialog, and ends it', async () => {
    const { twin } = await drawn(damaged());
    twin.fail(
      'reset',
      undefined,
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store.',
      ),
    );
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    twin.set({ status: USABLE, credentials: {}, bindings: {} });
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'resetFailed');
    twin.fail('reset', undefined, undefined);
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Try again' }));
    expect(phraseField()).toHaveValue('');
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(resetCalls(twin)).toBe(2);
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
  });

  it('says the status could not be read after a reset, with the way to read again, and not that the store was reset', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    twin.fail('status', undefined, new Error('x'));
    fireEvent.click(confirmOf());
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'unreachable');
    twin.fail('status', undefined, undefined);
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'empty');
  });

  it('says its panels in a title and one short line, with no text that points at another', async () => {
    const { twin } = await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect((panelOf()!.textContent ?? '').length).toBeLessThan(80);
    cleanup();
    const failing = await drawn(damaged());
    failing.twin.fail('reset', undefined, new Error('x'));
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect((panelOf()!.textContent ?? '').length).toBeLessThan(80);
    expect(panelOf()!.textContent).not.toMatch(/above|below|message|see /i);
    expect(twin.calls.filter((call) => call.name === 'reset')).toHaveLength(1);
  });

  it('is asked of the host by nothing but the dialog: not by an event, by Refresh, by a retry or by coming back', async () => {
    const { twin, clock: timers } = await drawn(damaged());
    await act(async () => {
      twin.emit({ kind: 'reset' });
      twin.emit({ kind: 'status', status: unusable('damaged', 'user') });
      twin.emit({ kind: 'changed', credential: 'cr-ci-token', change: 'deleted' });
      twin.emitInventory();
      twin.emitReconnect();
      timers.fire(COALESCE_MS);
    });
    fireEvent.click(screen.getByRole('button', { name: 'Refresh Credentials' }));
    await flush();
    expect(resetCalls(twin)).toBe(0);
  });

  it('finds no violation in the dialog, in the panel that says the store was reset and in the one that says it failed', async () => {
    await drawn(damaged());
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    expect(await violationsOf(dialogOf())).toEqual([]);
    vi.useFakeTimers();
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'reset');
    expect(await violationsOf(pageOf())).toEqual([]);
    cleanup();
    vi.useFakeTimers();
    const failing = await drawn(damaged());
    failing.twin.fail('reset', undefined, new Error('x'));
    fireEvent.click(within(panelOf()!).getByRole('button', { name: 'Reset store' }));
    type(PHRASE);
    fireEvent.click(confirmOf());
    await flush();
    expect(panelOf()).toHaveAttribute('data-cu-state', 'resetFailed');
    expect(await violationsOf(pageOf())).toEqual([]);
  });
});

/** The source of axe-core, from the kit package that depends on it (the root has none), run in the test's own window. */
const AXE = readFileSync(
  createRequire(
    path.join(path.dirname(fileURLToPath(import.meta.url)), '../../../packages/kit/package.json'),
  ).resolve('axe-core/axe.min.js'),
  'utf8',
);

type Axe = {
  readonly run: (
    context: Element,
    options: Record<string, unknown>,
  ) => Promise<{
    readonly violations: ReadonlyArray<{
      readonly id: string;
      readonly nodes: ReadonlyArray<{ readonly target: readonly string[] }>;
    }>;
  }>;
};

/** axe-core in the test's window, loaded once. */
function axeOf(): Axe {
  if (!('axe' in window)) {
    new Function(AXE).call(window);
  }

  // What axe-core puts on the window, which has no type of its own here.
  return Reflect.get(window, 'axe') as Axe;
}

/** The page itself: the window's tooltip and hover-card hosts the tests render beside it are the kit's own, and have their own tests. */
const pageOf = (): Element => document.querySelector('[data-cu-page]')!;

async function violationsOf(container: Element): Promise<string[]> {
  // The timers are the test's: axe waits on none when the page is already settled.
  vi.useRealTimers();
  const result = await axeOf().run(container, {
    rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
  });
  return result.violations.map(
    (violation) =>
      `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
  );
}

describe('axe-core in jsdom', () => {
  it('finds no violation in a store with every kind of credential, with a row chosen', async () => {
    await drawn();
    press('Show details of deploy token');
    expect(await violationsOf(pageOf())).toEqual([]);
  });

  it('finds no violation in a locked store, a build with no keychain, a damaged store and an empty one', async () => {
    for (const world of [
      { ...filled(NOW), status: unusable('custody-locked', 'retry') },
      { ...filled(NOW), status: unusable('no-custody', 'user') },
      { ...filled(NOW), status: unusable('damaged', 'user') },
      { status: USABLE, plugins: [], credentials: {}, bindings: {} },
    ]) {
      vi.useFakeTimers();
      await drawn(world);
      expect(await violationsOf(pageOf())).toEqual([]);
      cleanup();
    }
  });
});

describe('what no plugin can put on the page', () => {
  const SENTINEL = 'SENTINEL-sk_live_4242';

  it("shows nothing a credential holds, even when the host's answer carries a member it never promised", async () => {
    const world = filled(NOW);
    // Members the page never reads, spread into the wire objects the host answers with.
    const planted = { material: SENTINEL, secret: SENTINEL, token: SENTINEL, value: SENTINEL };
    const leaky: WireCredential = { ...stored({ id: 'cr-leak', label: 'leaky' }), ...planted };
    const status: WireStatus = { ...USABLE, ...planted };
    await drawn({
      ...world,
      credentials: { ...world.credentials, atlas: [leaky, ...(world.credentials.atlas ?? [])] },
      status,
    });
    expect(labels()).toContain('leaky');
    expect(document.body.innerHTML).not.toContain(SENTINEL);
    expect(
      JSON.stringify([{ ...window.localStorage }, { ...window.sessionStorage }]),
    ).not.toContain(SENTINEL);
  });

  // The plugin-fed fields: a credential's label, a type, a plugin's name, a connection's name, the issuer's name and its declarations. Each is planted with markup, a link, a bidirectional override, an escape and a megabyte of text.
  const HOSTILE: ReadonlyArray<readonly [string, string]> = [
    ['markup', '<img src=x onerror=alert(1)><script>alert(2)</script>'],
    ['link', 'javascript:alert(1) https://evil.example/'],
    ['override', 'pay\u202Epal\u2066 and\u200B more'],
    ['escape', '\u001b[31mred\u001b]0;pwned\u0007 text'],
    ['megabyte', 'x'.repeat(1_000_000)],
  ];

  for (const [name, text] of HOSTILE) {
    it(`draws only cleaned, bounded text for ${name} in every field a plugin feeds: it creates no element, no link, and keeps the layout bounded`, async () => {
      const world: World = {
        status: USABLE,
        plugins: [
          { id: 'atlas', name: text, running: true },
          { id: 'issuer', name: text, running: true },
        ],
        credentials: {
          atlas: [
            stored({ id: 'cr-a', label: text, type: text }),
            issued({
              id: 'cr-b',
              label: `${text} b`,
              type: text,
              issued: {
                issuerPlugin: 'issuer',
                issuer: text,
                parameters: { candidate: text, maxLeaseSeconds: 300 },
                lease: {
                  state: 'active',
                  failure: '',
                  expires: new Date(NOW + 60_000).toISOString(),
                },
              },
            }),
          ],
          issuer: [],
        },
        bindings: {
          atlas: [
            {
              connection: 'k',
              slot: text,
              credential: 'cr-a',
              exists: true,
              status: 'ready',
              damaged: false,
            },
            {
              connection: 'k',
              slot: text,
              credential: 'cr-b',
              exists: true,
              status: 'ready',
              damaged: false,
            },
          ],
        },
      };
      const { view } = await drawn(world, [connection('atlas', 'k', text)]);
      fireEvent.click(screen.getAllByRole('button', { name: /^Show details of / })[1]);
      const page = view.container;
      expect(page.querySelector('img, script, iframe, object, embed, link')).toBeNull();
      expect(page.querySelector('a[href], [href], [src], [onerror], [onclick]')).toBeNull();
      expect(page.textContent).not.toMatch(/[\u202A-\u202E\u2066-\u2069\u200B\u001b]/);
      expect(page.textContent).not.toContain('pwned');
      // Each field is bounded: a megabyte of text is cut to what a row holds, not drawn.
      expect(page.textContent?.length ?? 0).toBeLessThan(9000);
      expect(
        [...page.querySelectorAll('[id]')].filter((element) =>
          /alert|pwned|evil|pay/i.test(element.id),
        ),
      ).toEqual([]);
    });
  }
});

describe('a connection the host refused to start on a credential', () => {
  const refused = FILLED_CONNECTIONS.map((entry) =>
    entry.key === 'review'
      ? connection('atlas', 'review', 'Review apps', 'failed', 'CREDENTIAL_AUDIENCE_MISMATCH')
      : entry,
  );

  it("says why under the credential's Used by, naming the connection, in the page's words for the host's code, and says the state the window gives it", async () => {
    const { connections } = await drawn(filled(NOW), refused);
    press('Show details of build token');
    const detail = within(detailOf());
    expect(
      detail.getByText(
        'Not valid for this server. Use another credential, or point the connection at the server it was issued for.',
      ),
    ).toBeInTheDocument();
    expect(detail.getByText('Review apps', { selector: 'strong' })).toBeInTheDocument();
    expect(detail.getByRole('list', { name: 'What uses this credential' })).toHaveTextContent(
      'Review appsConnection failed',
    );
    // A connection that came back says nothing of the refusal.
    act(() => {
      connections.set(FILLED_CONNECTIONS);
    });
    expect(within(detailOf()).queryByText(/Not valid for this server/)).toBeNull();
  });

  it('says nothing for a connection that failed for a reason that is no refusal of its credential', async () => {
    await drawn(
      filled(NOW),
      FILLED_CONNECTIONS.map((entry) =>
        entry.key === 'review'
          ? connection('atlas', 'review', 'Review apps', 'unauthorized', 'UNAUTHORIZED')
          : entry,
      ),
    );
    press('Show details of build token');
    expect(detailOf().querySelector('[data-cu-part="refusal"]')).toBeNull();
  });
});

describe('the header after Refresh', () => {
  it('says Refreshing… while the read runs, and nothing once it ended well: no Updated notice is left in the header', async () => {
    const { twin } = await drawn();
    const reads = twin.calls.length;
    press('Refresh Credentials');
    expect(screen.queryAllByText('Refreshing…').length).toBeGreaterThan(0);
    await flush();
    expect(twin.calls.length).toBeGreaterThan(reads);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(800);
    });
    expect(screen.queryAllByText('Refreshing…')).toHaveLength(0);
    expect(screen.queryByRole('article', { name: 'Success: Refresh Credentials' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Refresh Credentials' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });
});

describe('deleting a credential', () => {
  const deleteDialog = (): HTMLElement => screen.getByRole('dialog', { name: 'Delete credential' });
  const removals = (twin: Twin) => twin.calls.filter((call) => call.name === 'remove');
  const ask = (name: string): void => {
    press(`Show details of ${name}`);
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Delete' }));
  };

  it('asks first: the dialog names the credential, Cancel leaves everything as it was, and the host is asked nothing', async () => {
    const { twin } = await drawn();
    ask('dev-login');
    expect(within(deleteDialog()).getByText('dev-login')).toBeInTheDocument();
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Delete credential' })).toBeNull();
    expect(removals(twin)).toEqual([]);
    expect(labels()).toContain('dev-login');
  });

  it('deletes at the host once confirmed, reads the list again without it, and puts the detail away', async () => {
    const { twin } = await drawn();
    ask('dev-login');
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Delete' }));
    await flush();
    expect(removals(twin)).toMatchObject([{ plugin: 'atlas', id: 'cr-dev-login' }]);
    expect(screen.queryByRole('dialog', { name: 'Delete credential' })).toBeNull();
    expect(labels()).not.toContain('dev-login');
    expect(labels()).toHaveLength(15);
    expect(within(detailOf()).queryByRole('heading', { level: 2 })).toBeNull();
  });

  it('asks for the name to be typed before it deletes a credential that connections use, and says what that does to them', async () => {
    const { twin } = await drawn();
    ask('ci-token');
    expect(deleteDialog()).toHaveTextContent('2 connections use it and are refused its next start');
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Delete' }));
    await flush();
    expect(removals(twin)).toEqual([]);
    fireEvent.change(
      within(deleteDialog()).getByRole('textbox', { name: 'Type ci-token to confirm' }),
      { target: { value: 'ci-token' } },
    );
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Delete' }));
    await flush();
    expect(removals(twin)).toHaveLength(1);
    expect(labels()).not.toContain('ci-token');
  });

  it('says why when the host refuses, keeps the dialog and the credential, and deletes when the person asks again', async () => {
    const { twin } = await drawn();
    twin.fail(
      'remove',
      'atlas',
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store. Try again.',
      ),
    );
    ask('dev-login');
    const before = deleteDialog().textContent ?? '';
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Delete' }));
    await flush();
    expect((deleteDialog().textContent ?? '').length).toBeGreaterThan(before.length);
    expect(labels()).toContain('dev-login');
    twin.fail('remove', 'atlas', undefined);
    fireEvent.click(within(deleteDialog()).getByRole('button', { name: 'Delete' }));
    await flush();
    expect(screen.queryByRole('dialog', { name: 'Delete credential' })).toBeNull();
    expect(labels()).not.toContain('dev-login');
  });

  it('offers no Delete for a binding whose credential is gone', async () => {
    await drawn();
    press('Show details of Missing credential');
    expect(within(detailOf()).queryByRole('button', { name: 'Delete' })).toBeNull();
  });
});

describe('entering a credential', () => {
  const SECRET = 'correct-horse-battery-staple-4821';
  const sheetOf = (title: string): HTMLElement => screen.getByRole('dialog', { name: title });
  const boxOf = (sheet: HTMLElement, name: RegExp): HTMLElement =>
    within(sheet).getByLabelText(name);
  const writes = (twin: Twin, name: string) => twin.calls.filter((call) => call.name === name);
  /** Chooses an option of a select whose options carry marks (`RichSelect`): it opens its list, a popup in the top layer outside the sheet, and chooses the row by its name. */
  const choose = (select: HTMLElement, option: string): void => {
    fireEvent.click(select);
    fireEvent.click(within(screen.getByRole('listbox')).getByRole('option', { name: option }));
  };

  /** The sheet of a new credential, at the gallery of kinds: no kind is chosen for the person, and nothing is asked until one is. */
  const openNew = async (): Promise<HTMLElement> => {
    press('New credential');
    await flush();
    return sheetOf('New credential');
  };

  /** The kind a test stands for each type of the SDK with: the catalog's most general one. A type that no kind is for is a card of its own, by its title. */
  const KIND_OF: Readonly<Record<string, string>> = {
    'core.bearer/v1': 'generic.bearer',
    'core.basic/v1': 'generic.login',
    'core.x509/v1': 'generic.tls',
    'core.ssh-key/v1': 'ssh.key',
    'core.ssh-cert/v1': 'ssh.cert',
    'core.aws-credentials/v1': 'aws.access-keys',
    'core.opaque/v1': 'generic.secret',
    'core.oauth-token-set/v1': 'generic.oauth-tokens',
  };

  /** Chooses the card of a kind by its title in the gallery (going back to it first where a form is open) and goes on to its form: no plugin is asked for, whoever takes the kind. */
  const pick = (sheet: HTMLElement, title: string): void => {
    const back = within(sheet).queryByRole('button', { name: 'Change kind' });
    if (back !== null) {
      fireEvent.click(back);
    }

    fireEvent.click(within(sheet).getByRole('radio', { name: title }));
    fireEvent.click(within(sheet).getByRole('button', { name: 'Next' }));
  };

  /** Chooses the kind of a type of the SDK (the catalog's most general one) or the card of a type that no kind is for (by its title). */
  const typeOf = (sheet: HTMLElement, id: string): void => {
    pick(sheet, kindOf(KIND_OF[id] ?? '')?.title ?? typeTitle(id));
  };

  /** What a plugin that keeps AWS credentials declares for them: the SDK's canonical type, whose field names are names and not words. */
  const AWS: WireDeclarations = {
    reason: '',
    maxLabelBytes: 256,
    types: [
      {
        id: 'core.aws-credentials/v1',
        fields: [
          {
            name: 'access_key_id',
            secret: false,
            required: true,
            format: 'aws-access-key-id',
            multiline: false,
            maxBytes: 0,
          },
          {
            name: 'secret_access_key',
            secret: true,
            required: true,
            format: 'aws-secret-access-key',
            multiline: false,
            maxBytes: 0,
          },
          {
            name: 'session_token',
            secret: true,
            required: false,
            format: 'aws-session-token',
            multiline: false,
            maxBytes: 0,
          },
        ],
      },
    ],
  };

  it('offers the kinds in their categories, each card by its title, and draws the fields of a kind with the secret masked', async () => {
    await drawn();
    const sheet = await openNew();
    const cards = within(sheet).getByRole('radiogroup', { name: 'Kind of credential' });
    for (const title of [
      'Bearer token',
      'Username and password',
      'TLS certificate and key',
      'SSH private key',
      'SSH certificate',
    ]) {
      expect(within(cards).getByRole('radio', { name: title })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
    }

    // A kind is known by its title and its mark, and never by the id of its type.
    expect(cards).not.toHaveTextContent('core.');
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    typeOf(sheet, 'core.basic/v1');
    expect(boxOf(sheet, /^Username/)).not.toHaveAttribute('type', 'password');
    expect(boxOf(sheet, /^Password/)).toHaveAttribute('type', 'password');
  });

  it('creates what was entered once: the host gets the material of the declared fields, the secret is never drawn, and the list gains the credential', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.basic/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'staging login' } });
    fireEvent.change(boxOf(sheet, /^Username/), { target: { value: 'deploy' } });
    fireEvent.change(boxOf(sheet, /^Password/), { target: { value: SECRET } });
    expect(document.body.innerHTML).not.toContain(SECRET);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toMatchObject([
      {
        plugin: 'atlas',
        type: 'core.basic/v1',
        label: 'staging login',
        material: { username: 'deploy', password: SECRET },
      },
    ]);
    expect(screen.queryByRole('dialog', { name: 'New credential' })).toBeNull();
    expect(labels()).toContain('staging login');
    expect(document.body.innerHTML).not.toContain(SECRET);
  });

  // What is typed for a credential is kept nowhere: it is asked about before the window goes.
  it('holds what is typed for a new credential as a draft of the window, and not a kind alone', async () => {
    await drawn();
    const sheet = await openNew();
    const held = () => heldDrafts().map((draft) => draft.title);
    typeOf(sheet, 'core.basic/v1');
    expect(held()).toEqual([]);
    fireEvent.change(boxOf(sheet, /^Password/), { target: { value: SECRET } });
    expect(held()).toEqual(['New credential']);
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'staging login' } });
    expect(held()).toEqual(['staging login']);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    expect(held()).toEqual([]);
  });

  it('starts at the gallery: no kind is chosen for the person, no plugin is asked, and Next says what to do', async () => {
    const { twin } = await drawn();
    press('New credential');
    await flush();
    const sheet = sheetOf('New credential');
    expect(
      within(sheet)
        .getAllByRole('radio')
        .some((card) => card.getAttribute('aria-checked') === 'true'),
    ).toBe(false);
    expect(within(sheet).queryByRole('combobox')).toBeNull();
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAccessibleDescription(
      'Choose a kind of credential.',
    );
    expect(within(sheet).getByRole('searchbox')).toHaveFocus();
    // What the plugins declare was read with the inventory, once for each: the gallery is made of it, and choosing a kind asks nothing more.
    expect(
      twin.calls.filter((call) => call.name === 'declarations').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'delta-vault']);
    typeOf(sheet, 'core.bearer/v1');
    expect(boxOf(sheet, /^Name/)).toHaveFocus();
    const back = within(sheet).getByRole('button', { name: 'Change kind' });
    back.focus();
    fireEvent.click(back);
    expect(within(sheet).getByRole('searchbox')).toHaveFocus();
    expect(
      twin.calls.filter((call) => call.name === 'declarations').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'delta-vault']);
  });

  it("draws the official mark of its brand on the card of a kind that is a brand's product, and its category's glyph on a generic one", async () => {
    await drawn();
    const sheet = await openNew();
    const cards = within(sheet).getAllByRole('radio');
    const cardOf = (title: string): HTMLElement => {
      const card = cards.find((radio) => radio.textContent?.startsWith(title));
      if (card === undefined) {
        throw new Error(`No card of ${title}.`);
      }

      return card;
    };

    for (const [title, brand] of [
      ['AWS access keys', 'amazonwebservices'],
      ['GitHub token', 'github'],
      ['Redis login', 'redis'],
      ['MongoDB login', 'mongodb'],
    ] as const) {
      expect(
        cardOf(title).querySelector('[data-ov-brand]')?.getAttribute('data-ov-brand'),
        title,
      ).toBe(brand);
    }

    for (const title of ['Bearer token', 'Database login', 'SSH private key']) {
      expect(cardOf(title).querySelector('[data-ov-brand]'), title).toBeNull();
    }
  });

  it("draws the mark of the brand a plugin's manifest names on the cards of its types and issuers, ahead of the glyph they declare, and the declared glyph on those of a plugin that names no brand", async () => {
    const declared = filled(NOW);
    await drawn({
      ...declared,
      plugins: declared.plugins.map((plugin) =>
        plugin.id === 'delta-vault' ? { ...plugin, icon: 'SiVault' } : plugin,
      ),
    });
    const sheet = await openNew();
    const cards = within(sheet).getAllByRole('radio');
    const branded = cards
      .filter((card) => card.querySelector('[data-ov-brand="vault"]') !== null)
      .map((card) => card.textContent ?? '');
    expect(branded).toContain('tokensIssued by Delta Vault');
    expect(branded).toContain('certsIssued by Delta Vault');
    // The cards of another plugin's types and issuers keep what they declare, and the kinds of the catalog their own marks.
    expect(
      cards.filter(
        (card) =>
          card.querySelector('[data-ov-brand="vault"]') === null &&
          card.querySelector('[data-ov-brand]') !== null,
      ).length,
    ).toBeGreaterThan(0);
  });

  it("labels the fields of a kind by their names read as words, groups them in the kind's sections, leaves out what the kind hides, and marks a secret by a lock, not by a word in or under its label", async () => {
    await drawn({ ...filled(NOW), declarations: { atlas: AWS } });
    const sheet = await openNew();
    typeOf(sheet, 'core.aws-credentials/v1');
    expect(sheet).toHaveTextContent('AWS access keys');
    expect(
      within(sheet)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual(['Credential', 'Access keys']);
    expect([...sheet.querySelectorAll('label')].map((label) => label.textContent)).toEqual([
      'Name*',
      'Access key ID*',
      'Secret access key*',
    ]);
    // No name of a field and no id of a type is said anywhere in the form.
    expect(sheet).not.toHaveTextContent(/access_key_id|secret_access_key|session_token|core\.aws/);
    // A secret has a lock beside its label, named Secret, which describes its field; a field that is no secret has none.
    expect(within(sheet).getAllByRole('img', { name: 'Secret' })).toHaveLength(1);
    expect(boxOf(sheet, /^Secret access key/)).toHaveAccessibleDescription(
      /Secret\. Hidden as you type it/,
    );
    expect(boxOf(sheet, /^Access key ID/)).not.toHaveAccessibleDescription(/Secret/);
    // The temporary kind of the same type asks for the session token too, which the first leaves out.
    pick(sheet, 'AWS temporary credentials');
    expect(
      within(sheet)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual(['Credential', 'Access keys']);
    expect([...sheet.querySelectorAll('label')].map((label) => label.textContent)).toEqual([
      'Name*',
      'Access key ID*',
      'Secret access key*',
      'Session token*',
    ]);
    expect(within(sheet).getAllByRole('img', { name: 'Secret' })).toHaveLength(2);
  });

  it("says the label of a field where the host's refusal names it, as the form does: the name of the field is in no text and no attribute of the sheet", async () => {
    const { twin } = await drawn({ ...filled(NOW), declarations: { atlas: AWS } });
    const sheet = await openNew();
    typeOf(sheet, 'core.aws-credentials/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'prod keys' } });
    fireEvent.change(boxOf(sheet, /^Access key ID/), { target: { value: 'AKIAEXAMPLE' } });
    for (const [code, sentence, said] of [
      [
        'CREDENTIAL_FIELD_MISSING',
        'The field "access_key_id" is required. Enter a value for it.',
        'The field "Access key ID" is required. Enter a value for it.',
      ],
      [
        'CREDENTIAL_FIELD_TOO_LARGE',
        'The value of "secret_access_key" is too large. Shorten it.',
        'The value of "Secret access key" is too large. Shorten it.',
      ],
    ] as const) {
      twin.fail('create', 'atlas', refusal('omniview:validation', code, 422, sentence));
      // A refusal drops the secrets, so the one that the form asks for is typed again.
      fireEvent.change(boxOf(sheetOf('New credential'), /^Secret access key/), {
        target: { value: SECRET },
      });
      fireEvent.click(within(sheetOf('New credential')).getByRole('button', { name: 'Create' }));
      await flush();
      const refused = sheetOf('New credential');
      expect(within(refused).getByText(said)).toBeInTheDocument();
      expect(refused.innerHTML).not.toContain('access_key_id');
      expect(refused.innerHTML).not.toContain('secret_access_key');
    }
  });

  it('never asks which plugin keeps a credential, whoever takes the kind: the form is drawn from what the first plugin that declares it says, and the host is sent the credential once', async () => {
    const KEYS: WireDeclarations = {
      reason: '',
      maxLabelBytes: 256,
      types: [
        {
          id: 'core.bearer/v1',
          origin: 'core',
          owner: '',
          title: 'Bearer token',
          fields: [
            {
              name: 'token',
              secret: true,
              required: true,
              format: '',
              multiline: false,
              maxBytes: 0,
            },
          ],
        },
      ],
    };
    const { twin } = await drawn({
      ...filled(NOW),
      declarations: { atlas: KEYS, borealis: KEYS, 'delta-vault': KEYS },
    });
    const sheet = await openNew();
    typeOf(sheet, 'core.bearer/v1');
    // Three running plugins declare the type and none is asked for: the form is the kind's, at once.
    expect(within(sheet).queryByRole('combobox', { name: /^(Keep for|Plugin)/ })).toBeNull();
    expect(within(sheet).queryByText('Choose a plugin.')).toBeNull();
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'deploy token' } });
    fireEvent.change(within(sheet).getByLabelText(/^Token/), {
      target: { value: 'never-an-example' },
    });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(twin.calls.filter((call) => call.name === 'create')).toMatchObject([
      { plugin: 'atlas' },
    ]);
    expect(
      twin.calls.filter((call) => call.name === 'declarations').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'delta-vault']);
  });

  it('warns, once a value has rested, that it is not the shape its field says, in words that never hold the value, and does not turn Create off', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.aws-credentials/v1');
    const NOT_A_KEY_ID = 'wrong-id-1234567890';
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'aws keys' } });
    fireEvent.change(boxOf(sheet, /^Access key ID/), { target: { value: NOT_A_KEY_ID } });
    fireEvent.change(boxOf(sheet, /^Secret access key/), { target: { value: SECRET } });
    // A value that was just typed is not told it is wrong at every key.
    expect(sheet.textContent).not.toContain('key ID starts with');
    await act(async () => {
      vi.advanceTimersByTime(700);
    });
    expect(sheet.textContent).toContain(
      'A long-lived key ID starts with AKIA. For ASIA, use temporary credentials.',
    );
    expect(sheet.textContent).toContain('A secret access key has 40 characters. Copy it again.');
    expect(sheet.textContent).not.toContain(NOT_A_KEY_ID);
    expect(document.body.innerHTML).not.toContain(SECRET);
    expect(within(sheet).getByRole('button', { name: 'Create' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    // A key that begins as the kind says but is not the shape of a key ID is told by the format's line instead.
    fireEvent.change(boxOf(sheet, /^Access key ID/), { target: { value: 'AKIA123' } });
    await act(async () => {
      vi.advanceTimersByTime(700);
    });
    expect(sheet.textContent).toContain('A key ID starts with AKIA or ASIA and has 20 characters.');
    expect(sheet.textContent).not.toContain('A long-lived key ID starts with');
    // A value that is typed over it is not warned of until it rests, and a value that fits is warned of nothing.
    fireEvent.change(boxOf(sheet, /^Access key ID/), { target: { value: 'AKIAIOSFODNN7EXAMPLE' } });
    expect(sheet.textContent).not.toContain('key ID starts with');
    await act(async () => {
      vi.advanceTimersByTime(700);
    });
    expect(sheet.textContent).not.toContain('key ID starts with');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toMatchObject([
      {
        plugin: 'atlas',
        type: 'core.aws-credentials/v1',
        label: 'aws keys',
        material: { access_key_id: 'AKIAIOSFODNN7EXAMPLE', secret_access_key: SECRET },
      },
    ]);
  });

  it('asks a format once for each value that rests, and not again at a render that a key in another field causes', async () => {
    await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.aws-credentials/v1');
    // It begins as the kind says, so that what is asked of it is its format.
    fireEvent.change(boxOf(sheet, /^Access key ID/), { target: { value: 'AKIA123' } });
    await act(async () => {
      vi.advanceTimersByTime(700);
    });
    expect(sheet.textContent).toContain('A key ID starts with AKIA or ASIA and has 20 characters.');
    const asked = vi.mocked(warningOf).mock.calls.length;
    expect(asked).toBeGreaterThan(0);
    // A key in the name renders the form each time, and asks the format of the key ID nothing.
    for (const name of ['a', 'ab', 'abc']) {
      fireEvent.change(boxOf(sheet, /^Name/), { target: { value: name } });
    }

    expect(vi.mocked(warningOf).mock.calls.length).toBe(asked);
  });

  it('says nothing of a value in a field whose format the page does not check, whatever the value is', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.basic/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'login' } });
    fireEvent.change(boxOf(sheet, /^Username/), {
      target: { value: 'not an email, and the field declares no format' },
    });
    await act(async () => {
      vi.advanceTimersByTime(700);
    });
    expect(sheet.querySelectorAll('[data-ov-part="message"]')).toHaveLength(0);
    expect(writes(twin, 'create')).toEqual([]);
  });

  it('says what is missing beside the command that is off, one thing at a time in the order the form is drawn, and sends nothing', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAccessibleDescription(
      'Choose a kind of credential.',
    );
    typeOf(sheet, 'core.bearer/v1');
    const create = () => within(sheet).getByRole('button', { name: 'Create' });
    expect(create()).toHaveAttribute('aria-disabled', 'true');
    expect(create()).toHaveAccessibleDescription('Name it.');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'staging token' } });
    expect(create()).toHaveAccessibleDescription('Enter token.');
    fireEvent.click(create());
    expect(writes(twin, 'create')).toEqual([]);
    fireEvent.change(boxOf(sheet, /^Token/), { target: { value: SECRET } });
    expect(create()).not.toHaveAttribute('aria-disabled', 'true');
  });

  it('says why when the host refuses, keeps the name and what is not secret, forgets the secret, and creates when the person types it again', async () => {
    const { twin } = await drawn();
    twin.fail(
      'create',
      'atlas',
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store. Try again.',
      ),
    );
    const sheet = await openNew();
    typeOf(sheet, 'core.basic/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'deploy login' } });
    fireEvent.change(boxOf(sheet, /^Username/), { target: { value: 'deploy' } });
    fireEvent.change(boxOf(sheet, /^Password/), { target: { value: SECRET } });
    const before = sheet.textContent ?? '';
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    const refused = sheetOf('New credential');
    expect((refused.textContent ?? '').length).toBeGreaterThan(before.length);
    expect(labels()).not.toContain('deploy login');
    // What is not secret stays, and the secret is gone from the box.
    expect(boxOf(refused, /^Name/)).toHaveValue('deploy login');
    expect(boxOf(refused, /^Username/)).toHaveValue('deploy');
    expect(boxOf(refused, /^Password/)).toHaveValue('');
    // The form is no buffer of it: asking again without typing it sends nothing, and says what is missing.
    twin.fail('create', 'atlas', undefined);
    fireEvent.click(within(refused).getByRole('button', { name: 'Create' }));
    await flush();
    expect(within(refused).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      'Enter password.',
    );
    expect(writes(twin, 'create')).toHaveLength(1);
    fireEvent.change(boxOf(refused, /^Password/), { target: { value: SECRET } });
    fireEvent.click(within(refused).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toMatchObject([
      {},
      { label: 'deploy login', material: { username: 'deploy', password: SECRET } },
    ]);
    expect(screen.queryByRole('dialog', { name: 'New credential' })).toBeNull();
    expect(labels()).toContain('deploy login');
  });

  it('forgets the secret after a refused replacement as well, and asks for it again', async () => {
    const { twin } = await drawn();
    twin.fail(
      'replace',
      'atlas',
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store. Try again.',
      ),
    );
    press('Show details of ci-token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    fireEvent.change(boxOf(sheetOf('Replace values'), /^Token/), { target: { value: SECRET } });
    fireEvent.click(within(sheetOf('Replace values')).getByRole('button', { name: 'Replace' }));
    await flush();
    expect(boxOf(sheetOf('Replace values'), /^Token/)).toHaveValue('');
    twin.fail('replace', 'atlas', undefined);
    fireEvent.click(within(sheetOf('Replace values')).getByRole('button', { name: 'Replace' }));
    expect(
      within(sheetOf('Replace values')).getByRole('button', { name: 'Replace' }),
    ).toHaveAccessibleDescription('Enter token.');
    expect(writes(twin, 'replace')).toHaveLength(1);
  });

  it('forgets what was typed when another type is chosen: a secret typed for one type is not sent for another that has a field of the same name', async () => {
    const declared = (id: string): WireDeclarations['types'][number] => ({
      id,
      fields: [
        {
          name: 'token',
          secret: true,
          required: true,
          format: 'text',
          multiline: false,
          maxBytes: 64,
        },
      ],
    });
    const { twin } = await drawn({
      ...filled(NOW),
      declarations: {
        atlas: {
          reason: '',
          maxLabelBytes: 256,
          types: [declared('vendor.a/v1'), declared('vendor.b/v1')],
        },
      },
    });
    const sheet = await openNew();
    typeOf(sheet, 'vendor.a/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'either' } });
    fireEvent.change(boxOf(sheet, /^Token/), { target: { value: SECRET } });
    typeOf(sheet, 'vendor.b/v1');
    expect(boxOf(sheet, /^Token/)).toHaveValue('');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      'Enter token.',
    );
    expect(writes(twin, 'create')).toEqual([]);
  });

  /** What the plugin declares: a type of its own with the words it wants a form to say (`ENGINE_LOGIN`), and another with none. */
  const PRESENTED: WireDeclarations = {
    reason: '',
    maxLabelBytes: 256,
    types: [
      ENGINE_LOGIN,
      {
        id: 'atlas.plain/v1',
        fields: [
          {
            name: 'address',
            secret: false,
            required: true,
            format: 'url',
            multiline: false,
            maxBytes: 0,
          },
        ],
      },
    ],
  };
  const ENGINE = 'Engine login';

  it('draws what a plugin declares of a type in its own words: the title, what it is for and whose it is, the sections, for each field the label, what it is for and an example, the values of a field in a select, a field with an order first; and a secret with its lock and none of an example or a default', async () => {
    await drawn({ ...filled(NOW), declarations: { atlas: PRESENTED } });
    const sheet = await openNew();
    // The card says what the type is for, in the plugin's words, and the form is drawn from the type.
    expect(within(sheet).getByRole('radio', { name: ENGINE })).toHaveAccessibleDescription(
      /^Signs in to an engine\.\s*$/,
    );
    pick(sheet, ENGINE);
    expect(sheet).toHaveTextContent('Engine login');
    expect(
      within(sheet)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual(['Credential', 'Server', 'Sign in']);
    expect([...sheet.querySelectorAll('label')].map((label) => label.textContent)).toEqual([
      'Name*',
      'Engine*',
      'Server address*',
      'Access token*',
    ]);
    expect(boxOf(sheet, /^Server address/)).toHaveAttribute('placeholder', 'https://host:8200');
    expect(boxOf(sheet, /^Server address/)).toHaveAccessibleDescription(
      /^Where the engine listens\.\s*$/,
    );
    const engine = boxOf(sheet, /^Engine/);
    expect(engine.tagName).toBe('SELECT');
    expect([...(engine as HTMLSelectElement).options].map((option) => option.textContent)).toEqual([
      'Choose a value',
      'Key-value',
      'Database',
    ]);
    expect(boxOf(sheet, /^Access token/)).toHaveAttribute('type', 'password');
    expect(boxOf(sheet, /^Access token/)).toHaveAccessibleDescription(/From your account page\./);
    expect(sheet.innerHTML).not.toContain('never-an-example');
    expect(sheet.innerHTML).not.toContain('never-a-default');
  });

  it('starts a type from the defaults that it declares and another type from its own: what was typed for the one is not carried to the other, and no secret starts from a default', async () => {
    await drawn({ ...filled(NOW), declarations: { atlas: PRESENTED } });
    const sheet = await openNew();
    pick(sheet, ENGINE);
    expect(boxOf(sheet, /^Server address/)).toHaveValue('https://127.0.0.1:8200');
    expect(boxOf(sheet, /^Engine/)).toHaveValue('kv');
    expect(boxOf(sheet, /^Access token/)).toHaveValue('');
    fireEvent.change(boxOf(sheet, /^Server address/), {
      target: { value: 'https://typed.example' },
    });
    typeOf(sheet, 'atlas.plain/v1');
    expect(boxOf(sheet, /^Address/)).toHaveValue('');
    pick(sheet, ENGINE);
    expect(boxOf(sheet, /^Server address/)).toHaveValue('https://127.0.0.1:8200');
  });

  it("sends what the form started from with what was typed: the defaults are the material's values, and the secret is only what the person typed", async () => {
    const { twin } = await drawn({ ...filled(NOW), declarations: { atlas: PRESENTED } });
    const sheet = await openNew();
    pick(sheet, ENGINE);
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'engine login' } });
    fireEvent.change(boxOf(sheet, /^Access token/), { target: { value: SECRET } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toMatchObject([
      {
        plugin: 'atlas',
        type: 'atlas.engine/v1',
        label: 'engine login',
        material: { address: 'https://127.0.0.1:8200', engine: 'kv', token: SECRET },
      },
    ]);
  });

  it('keeps a value that the credential holds and the type does not offer among the choices of its field, so that the select says the value that is sent', async () => {
    const base = filled(NOW);
    const world: World = {
      ...base,
      declarations: { atlas: PRESENTED },
      credentials: {
        ...base.credentials,
        atlas: [stored({ id: 'cr-engine', label: 'engine login', type: 'atlas.engine/v1' })],
      },
      plain: { atlas: { 'cr-engine': { engine: 'legacy', address: 'https://old.example' } } },
    };
    await drawn(world);
    press('Show details of engine login');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    const sheet = sheetOf('Replace values');
    expect(boxOf(sheet, /^Server address/)).toHaveValue('https://old.example');
    expect(boxOf(sheet, /^Engine/)).toHaveValue('legacy');
    expect(
      [...(boxOf(sheet, /^Engine/) as HTMLSelectElement).options].map(
        (option) => option.textContent,
      ),
    ).toEqual(['Choose a value', 'Key-value', 'Database', 'legacy']);
  });

  it('lets a field that may be left empty return to empty among the values it offers, and asks for a value where one is required', async () => {
    const pick = (name: string, required: boolean) => ({
      name,
      secret: false,
      required,
      format: '',
      multiline: false,
      maxBytes: 0,
      choices: [
        { value: 'a', label: 'Alpha' },
        { value: 'b', label: 'Beta' },
      ],
    });
    await drawn({
      ...filled(NOW),
      declarations: {
        atlas: {
          reason: '',
          maxLabelBytes: 256,
          types: [{ id: 'atlas.pick/v1', fields: [pick('first', true), pick('second', false)] }],
        },
      },
    });
    const sheet = await openNew();
    typeOf(sheet, 'atlas.pick/v1');
    const first = boxOf(sheet, /^First/) as HTMLSelectElement;
    const second = boxOf(sheet, /^Second/) as HTMLSelectElement;
    expect([...first.options].map((option) => option.textContent)).toEqual([
      'Choose a value',
      'Alpha',
      'Beta',
    ]);
    expect([...second.options].map((option) => option.textContent)).toEqual([
      'None',
      'Alpha',
      'Beta',
    ]);
    fireEvent.change(second, { target: { value: 'b' } });
    expect(second).toHaveValue('b');
    fireEvent.change(second, { target: { value: '' } });
    expect(second).toHaveValue('');
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      'Name it.',
    );
  });

  // A field's name is the plugin's text, and the SDK takes any lower-case name: `constructor` and `toString` are names every object has, and `__proto__` is one it cannot be given.
  it.each<[string, boolean]>([
    ['constructor', false],
    ['constructor', true],
    ['__proto__', false],
    ['__proto__', true],
    ['toString', false],
    ['toString', true],
  ])(
    'draws a declared field named %s (secret: %s) like any other: it asks for it, and sends it as a member of the material',
    async (name, secret) => {
      const odd: WireDeclarations = {
        reason: '',
        maxLabelBytes: 256,
        types: [
          {
            id: 'vendor.odd/v1',
            fields: [
              { name, secret, required: true, format: 'text', multiline: false, maxBytes: 64 },
            ],
          },
        ],
      };
      const { twin } = await drawn({ ...filled(NOW), declarations: { atlas: odd } });
      const sheet = await openNew();
      typeOf(sheet, 'vendor.odd/v1');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
      expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
        'Name it.',
      );
      expect(writes(twin, 'create')).toEqual([]);
      fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'odd one' } });
      fireEvent.change(boxOf(sheet, new RegExp(`^${fieldLabel(name)}`)), {
        target: { value: SECRET },
      });
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
      await flush();
      expect(writes(twin, 'create').map((call) => JSON.stringify(call.material))).toEqual([
        JSON.stringify({ [name]: SECRET }),
      ]);
      expect(screen.queryByRole('dialog', { name: 'New credential' })).toBeNull();
    },
  );

  it('draws no section with nothing in it: the sheet that replaces values has the one of its values, the others have theirs', async () => {
    await drawn();
    const headings = (sheet: HTMLElement): Array<string | null> =>
      within(sheet)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent);
    press('Show details of ci-token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    expect(headings(sheetOf('Replace values'))).toEqual(['Values']);
    fireEvent.click(within(sheetOf('Replace values')).getByRole('button', { name: 'Cancel' }));
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Rename credential' }));
    await flush();
    expect(headings(sheetOf('Rename credential'))).toEqual(['Credential']);
    fireEvent.click(within(sheetOf('Rename credential')).getByRole('button', { name: 'Cancel' }));
    const created = await openNew();
    typeOf(created, 'core.bearer/v1');
    expect(headings(created)).toEqual(['Credential', 'Values']);
  });

  it('replaces everything a stored credential holds: it says every required field is entered again, sends the whole material, and the revision moves', async () => {
    const { twin } = await drawn();
    const revision =
      twin.world().credentials.atlas?.find((credential) => credential.label === 'ci-token')
        ?.revision ?? 0;
    press('Show details of ci-token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    const sheet = sheetOf('Replace values');
    expect(sheet).toHaveTextContent('Replaces everything it holds. Enter the secrets again');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Replace' }));
    expect(within(sheet).getByRole('button', { name: 'Replace' })).toHaveAccessibleDescription(
      'Enter token.',
    );
    expect(writes(twin, 'replace')).toEqual([]);
    fireEvent.change(boxOf(sheet, /^Token/), { target: { value: SECRET } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Replace' }));
    await flush();
    expect(writes(twin, 'replace')).toMatchObject([
      { plugin: 'atlas', material: { token: SECRET } },
    ]);
    expect(screen.queryByRole('dialog', { name: 'Replace values' })).toBeNull();
    expect(
      twin.world().credentials.atlas?.find((credential) => credential.label === 'ci-token')
        ?.revision,
    ).toBe(revision + 1);
    expect(document.body.innerHTML).not.toContain(SECRET);
  });

  it('starts a replacement from what the host holds of the fields that are no secret and leaves every secret empty, though the host answered one: the Replace goes with what is there and what was typed', async () => {
    const base = filled(NOW);
    const { twin } = await drawn({
      ...base,
      plain: {
        atlas: {
          'cr-dev-login': {
            username: 'ada@example.test',
            password: 'a-secret-the-host-should-not-have-sent',
          },
        },
      },
    });
    press('Show details of dev-login');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    const sheet = sheetOf('Replace values');
    expect(boxOf(sheet, /^Username/)).toHaveValue('ada@example.test');
    expect(boxOf(sheet, /^Password/)).toHaveValue('');
    expect(document.body.innerHTML).not.toContain('a-secret-the-host-should-not-have-sent');
    expect(within(sheet).getByRole('button', { name: 'Replace' })).toHaveAccessibleDescription(
      'Enter password.',
    );
    fireEvent.change(boxOf(sheet, /^Password/), { target: { value: SECRET } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Replace' }));
    await flush();
    expect(writes(twin, 'replace')).toMatchObject([
      { plugin: 'atlas', material: { username: 'ada@example.test', password: SECRET } },
    ]);
  });

  it('leaves the form empty when the host cannot say what it holds, and keeps what a person typed over what the host says late', async () => {
    const base = filled(NOW);
    const { twin } = await drawn({
      ...base,
      plain: { atlas: { 'cr-dev-login': { username: 'ada@example.test' } } },
    });
    twin.fail('plainFields', 'atlas', new Error('refused'));
    press('Show details of dev-login');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    expect(boxOf(sheetOf('Replace values'), /^Username/)).toHaveValue('');
    fireEvent.click(within(sheetOf('Replace values')).getByRole('button', { name: 'Cancel' }));
    twin.fail('plainFields', 'atlas', undefined);
    twin.hold('plainFields', 'atlas');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    const sheet = sheetOf('Replace values');
    fireEvent.change(boxOf(sheet, /^Username/), { target: { value: 'typed@example.test' } });
    twin.release();
    await flush();
    expect(boxOf(sheet, /^Username/)).toHaveValue('typed@example.test');
  });

  it('renames a stored credential from its own name, and the list shows the new one', async () => {
    const { twin } = await drawn();
    press('Show details of ci-token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Rename credential' }));
    await flush();
    const sheet = sheetOf('Rename credential');
    expect(boxOf(sheet, /^Name/)).toHaveValue('ci-token');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'ci-token (old)' } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Rename' }));
    await flush();
    expect(writes(twin, 'rename')).toMatchObject([{ plugin: 'atlas', label: 'ci-token (old)' }]);
    expect(labels()).toContain('ci-token (old)');
  });

  it('offers neither Replace values nor Rename for a credential a plugin issues, and still Delete', async () => {
    await drawn();
    press('Show details of archive token');
    expect(within(detailOf()).queryByRole('button', { name: 'Replace values' })).toBeNull();
    expect(within(detailOf()).queryByRole('button', { name: 'Rename credential' })).toBeNull();
    expect(within(detailOf()).getByRole('button', { name: 'Delete' })).toBeInTheDocument();
  });

  // A key and a certificate: the fields the SDK declares for its canonical types, each of several lines (`core.x509/v1`: a certificate chain and a private key that is secret; `core.ssh-key/v1`: a private key that is secret).
  const SENTINEL = 'b3BlbnNzaC1rZXktdjE-7f3a91c2';
  const KEY = `-----BEGIN OPENSSH PRIVATE KEY-----\n${SENTINEL}\nAAAAB3NzaC1lZDI1NTE5AAAAIPRIVATEKEYDEMO\n-----END OPENSSH PRIVATE KEY-----\n`;
  const CHAIN =
    '-----BEGIN CERTIFICATE-----\nMIIBdemoCertificateChain\n-----END CERTIFICATE-----\n';
  const paste = (box: HTMLElement, text: string): void => {
    fireEvent(
      box,
      createEvent.paste(box, {
        clipboardData: { getData: (kind: string) => (kind === 'text/plain' ? text : '') },
      }),
    );
  };

  /** Whether a text is anywhere the page keeps one: its markup, the value of any field, either storage. */
  const held = (text: string): boolean =>
    document.documentElement.outerHTML.includes(text) ||
    [...document.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>('input, textarea')].some(
      (box) => box.value.includes(text),
    ) ||
    JSON.stringify({ ...localStorage, ...sessionStorage }).includes(text);

  it("draws a certificate chain as a text area and a private key as a covered secret of several lines, each with the size line against the host's limit", async () => {
    await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.x509/v1');
    const chain = boxOf(sheet, /^Certificate chain/);
    const key = boxOf(sheet, /^Private key/);
    expect(chain.tagName).toBe('TEXTAREA');
    expect(chain).not.toHaveAttribute('data-ov-masked');
    expect(key.tagName).toBe('TEXTAREA');
    expect(key).toHaveAttribute('data-ov-masked', 'true');
    expect(within(sheet).getAllByText('0 lines, 0 of 65,536 bytes')).toHaveLength(2);
    paste(key, KEY);
    expect(
      within(sheet).getByText(`4 lines, ${String(KEY.length)} of 65,536 bytes`),
    ).toBeInTheDocument();
  });

  it('sends a pasted key to the host as it was pasted (LF line endings), with the chain typed beside it, and the key is in no field, markup or storage of the page', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.x509/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'mesh client' } });
    fireEvent.change(boxOf(sheet, /^Certificate chain/), { target: { value: CHAIN } });
    paste(boxOf(sheet, /^Private key/), KEY);
    // The covered field holds a bullet for each unit of the key and its line breaks, never the key.
    expect((boxOf(sheet, /^Private key/) as HTMLTextAreaElement).value).toMatch(/^[\u2022\n]+$/);
    expect(held(SENTINEL)).toBe(false);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toHaveLength(1);
    expect(writes(twin, 'create')[0]).toMatchObject({
      plugin: 'atlas',
      type: 'core.x509/v1',
      label: 'mesh client',
    });
    expect(writes(twin, 'create')[0]?.material?.private_key).toBe(KEY);
    expect(writes(twin, 'create')[0]?.material?.certificate_chain).toBe(CHAIN);
    expect(screen.queryByRole('dialog', { name: 'New credential' })).toBeNull();
    expect(labels()).toContain('mesh client');
    expect(held(SENTINEL)).toBe(false);
  });

  it('enters an SSH key from one covered field of several lines', async () => {
    const { twin } = await drawn();
    const sheet = await openNew();
    typeOf(sheet, 'core.ssh-key/v1');
    expect(within(sheet).getAllByRole('textbox')).toHaveLength(2);
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'deploy key' } });
    paste(boxOf(sheet, /^Private key/), KEY);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toHaveLength(1);
    expect(writes(twin, 'create')[0]).toMatchObject({
      type: 'core.ssh-key/v1',
      label: 'deploy key',
    });
    expect(Object.keys(writes(twin, 'create')[0]?.material ?? {})).toEqual(['private_key']);
    expect(writes(twin, 'create')[0]?.material?.private_key).toBe(KEY);
  });

  it('refuses a paste that would pass the limit of the field, whole and with its words: the field stays empty, and is asked for', async () => {
    const small: WireDeclarations = {
      reason: '',
      maxLabelBytes: 256,
      types: [
        {
          id: 'vendor.key/v1',
          fields: [
            {
              name: 'key',
              secret: true,
              required: true,
              format: 'pem-private-key',
              multiline: true,
              maxBytes: 40,
            },
          ],
        },
      ],
    };
    const { twin } = await drawn({ ...filled(NOW), declarations: { atlas: small } });
    const sheet = await openNew();
    typeOf(sheet, 'vendor.key/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'too big' } });
    paste(boxOf(sheet, /^Key/), KEY);
    expect(within(sheet).getByText(/^Paste refused/)).toBeInTheDocument();
    expect(within(sheet).getByText('0 lines, 0 of 40 bytes')).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      /^(Name it|Enter key)\./,
    );
    expect(writes(twin, 'create')).toEqual([]);
  });

  it('says a text typed past the limit of a field is too long, in bytes, and sends nothing', async () => {
    const small: WireDeclarations = {
      reason: '',
      maxLabelBytes: 256,
      types: [
        {
          id: 'vendor.cert/v1',
          fields: [
            {
              name: 'chain',
              secret: false,
              required: true,
              format: 'pem-certificate-chain',
              multiline: true,
              maxBytes: 40,
            },
          ],
        },
      ],
    };
    const { twin } = await drawn({ ...filled(NOW), declarations: { atlas: small } });
    const sheet = await openNew();
    typeOf(sheet, 'vendor.cert/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'too long' } });
    fireEvent.change(boxOf(sheet, /^Chain/), { target: { value: CHAIN } });
    expect(
      within(sheet).getByText(
        `3 lines, ${String(CHAIN.length)} of 40 bytes, ${String(CHAIN.length - 40)} over`,
      ),
    ).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    expect(within(sheet).getByText('Too long. Use 40 bytes or fewer.')).toBeInTheDocument();
    expect(writes(twin, 'create')).toEqual([]);
  });

  it('forgets a key the host refused, as it forgets any secret: the covered field is empty and asked for again, and the person pastes it again', async () => {
    const { twin } = await drawn();
    twin.fail(
      'create',
      'atlas',
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store. Try again.',
      ),
    );
    const sheet = await openNew();
    typeOf(sheet, 'core.ssh-key/v1');
    fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'deploy key' } });
    paste(boxOf(sheet, /^Private key/), KEY);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    const refused = sheetOf('New credential');
    expect(boxOf(refused, /^Name/)).toHaveValue('deploy key');
    expect(boxOf(refused, /^Private key/)).toHaveValue('');
    expect(within(refused).getByText('0 lines, 0 of 65,536 bytes')).toBeInTheDocument();
    expect(held(SENTINEL)).toBe(false);
    twin.fail('create', 'atlas', undefined);
    fireEvent.click(within(refused).getByRole('button', { name: 'Create' }));
    await flush();
    expect(within(refused).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      'Enter private key.',
    );
    expect(writes(twin, 'create')).toHaveLength(1);
    paste(boxOf(refused, /^Private key/), KEY);
    fireEvent.click(within(refused).getByRole('button', { name: 'Create' }));
    await flush();
    expect(writes(twin, 'create')).toHaveLength(2);
    expect(writes(twin, 'create')[1]?.material?.private_key).toBe(KEY);
  });

  // Escape is the field's while something is typed in a secret: it empties the box, and the form must forget the text with it, or the box would look empty and the host would be sent what it held.
  it.each<[string, string, RegExp, 'type' | 'paste']>([
    ['a secret of one line', 'core.basic/v1', /^Password/, 'type'],
    ['a covered secret of several lines', 'core.ssh-key/v1', /^Private key/, 'paste'],
  ])(
    'lets Escape empty %s, and the form forgets it: nothing is sent for it',
    async (_what, id, name, how) => {
      const { twin } = await drawn();
      const sheet = await openNew();
      typeOf(sheet, id);
      fireEvent.change(boxOf(sheet, /^Name/), { target: { value: 'forgotten' } });
      if (id === 'core.basic/v1') {
        fireEvent.change(boxOf(sheet, /^Username/), { target: { value: 'deploy' } });
      }

      if (how === 'paste') {
        paste(boxOf(sheet, name), KEY);
      } else {
        fireEvent.change(boxOf(sheet, name), { target: { value: SECRET } });
      }

      fireEvent.keyDown(boxOf(sheet, name), { key: 'Escape' });
      expect(boxOf(sheet, name)).toHaveValue('');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
      expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
        /^Enter /,
      );
      expect(writes(twin, 'create')).toEqual([]);
    },
  );

  it('replaces the values of a credential of a type with fields of several lines: every field is entered again, and the host gets the whole material', async () => {
    const { twin } = await drawn();
    press('Show details of mesh client certificate');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Replace values' }));
    await flush();
    const sheet = sheetOf('Replace values');
    expect(sheet).toHaveTextContent('Replaces everything it holds. Enter the secrets again');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Replace' }));
    expect(within(sheet).getByRole('button', { name: 'Replace' })).toHaveAccessibleDescription(
      /^Enter /,
    );
    expect(writes(twin, 'replace')).toEqual([]);
    fireEvent.change(boxOf(sheet, /^Certificate chain/), { target: { value: CHAIN } });
    paste(boxOf(sheet, /^Private key/), KEY);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Replace' }));
    await flush();
    expect(writes(twin, 'replace')).toHaveLength(1);
    expect(writes(twin, 'replace')[0]).toMatchObject({ plugin: 'atlas', id: 'cr-mesh-cert' });
    expect(writes(twin, 'replace')[0]?.material?.private_key).toBe(KEY);
    expect(writes(twin, 'replace')[0]?.material?.certificate_chain).toBe(CHAIN);
    expect(held(SENTINEL)).toBe(false);
  });

  it('gives a type with fields of several lines a wider sheet than one of single lines: a line of a key fits in it', async () => {
    await drawn();
    const sheet = await openNew();
    const size = (): string | null =>
      sheet.querySelector('[data-ov-size]')?.getAttribute('data-ov-size') ?? null;
    // The gallery is as wide as its cards need, the form of a key is as wide as a line of one, and the form of a token is narrow.
    expect(size()).toBe('standard');
    typeOf(sheet, 'core.bearer/v1');
    expect(size()).toBe('narrow');
    typeOf(sheet, 'core.x509/v1');
    expect(size()).toBe('standard');
  });

  it("goes on from an issuer's card to the sheet that makes an issued credential, with that issuer chosen, and not to a form of material", async () => {
    await drawn();
    const sheet = await openNew();
    fireEvent.click(within(sheet).getByRole('radio', { name: 'tokens' }));
    expect(within(sheet).getByRole('radio', { name: 'tokens' })).toHaveAccessibleDescription(
      'Issued by Delta Vault',
    );
    // An issuer whose plugin declares no category stands in the page's own group of them, and not in the category of a kind of what it makes.
    expect(
      within(within(sheet).getByRole('group', { name: /^Issued/ })).getByRole('radio', {
        name: 'tokens',
      }),
    ).toBeInTheDocument();
    expect(
      within(within(sheet).getByRole('group', { name: /^Cloud/ })).queryByRole('radio', {
        name: 'tokens',
      }),
    ).toBeNull();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Next' }));
    await flush();
    expect(screen.queryByRole('dialog', { name: 'New credential' })).toBeNull();
    const issued = sheetOf('New issued credential');
    expect(issued).toHaveTextContent('tokens');
    expect(within(issued).queryByRole('button', { name: 'Next' })).toBeNull();
  });

  it('says why a card cannot be chosen: a kind that no running plugin takes, and an issuer that the host does not serve; and goes on from neither', async () => {
    await drawn();
    const sheet = await openNew();
    const nobody = within(sheet).getByRole('radio', { name: 'OAuth tokens' });
    expect(nobody).toHaveAttribute('aria-disabled', 'true');
    expect(nobody).toHaveAccessibleDescription('No running plugin takes this.');
    const sso = within(sheet).getByRole('radio', { name: 'sso' });
    expect(sso).toHaveAttribute('aria-disabled', 'true');
    expect(sso).toHaveAccessibleDescription(
      'The host does not serve this issuer yet: may ask you to sign in.',
    );
    fireEvent.click(nobody);
    fireEvent.click(sso);
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('says that a plugin could not say what it accepts, with a Try again, and not that the plugins are being read for ever: the cards it may take are not known and not refused, and the command asks again', async () => {
    const { twin } = await drawn(filled(NOW), FILLED_CONNECTIONS, undefined, true, (own) => {
      own.fail('declarations', 'atlas', new Error('not loaded'));
    });
    const sheet = await openNew();
    expect(sheet).toHaveTextContent(
      "Couldn't read what some plugins accept, so some kinds may be missing.",
    );
    expect(sheet).not.toHaveTextContent('Reading what the plugins accept');
    expect(within(sheet).getByRole('radio', { name: 'OAuth tokens' })).toHaveAccessibleDescription(
      "Couldn't read what every plugin accepts.",
    );
    twin.fail('declarations', 'atlas', undefined);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(within(sheet).queryByRole('button', { name: 'Try again' })).toBeNull();
    expect(within(sheet).getByRole('radio', { name: 'OAuth tokens' })).toHaveAccessibleDescription(
      'No running plugin takes this.',
    );
    expect(within(sheet).getByRole('radio', { name: 'AWS access keys' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it('finds the cards that match every word of a search, says so when none does, and leaves nothing chosen that the search hides', async () => {
    await drawn();
    const sheet = await openNew();
    const search = within(sheet).getByRole('searchbox', { name: 'Search the kinds of credential' });
    fireEvent.click(within(sheet).getByRole('radio', { name: 'Bearer token' }));
    expect(within(sheet).getByRole('button', { name: 'Next' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    fireEvent.change(search, { target: { value: 'aws temp' } });
    expect(within(sheet).getAllByRole('radio')).toHaveLength(1);
    expect(
      within(sheet).getByRole('radio', { name: 'AWS temporary credentials' }),
    ).toBeInTheDocument();
    expect(within(sheet).getByRole('button', { name: 'Next' })).toHaveAccessibleDescription(
      'Choose a kind of credential.',
    );
    fireEvent.change(search, { target: { value: 'zzzz nothing like it' } });
    expect(within(sheet).queryAllByRole('radio')).toHaveLength(0);
    expect(sheet).toHaveTextContent('No kind of credential matches');
  });
});

describe('the marks of the plugins', () => {
  /** The window's plugin store as the rail reads it: each plugin names a glyph and a hue, and the host serves the image of one. */
  const marked = (): PluginSource => {
    const entry = (id: string, name: string, icon: string, accent: string, iconUrl?: string) => ({
      id,
      name,
      phase: 'ready',
      ...(iconUrl === undefined ? {} : { iconUrl }),
      contribution: { plugin: { name, accent }, rail: { icon } },
    });
    const entries = [
      entry('atlas', 'Atlas Deploy', 'rocket', 'teal', '/_/plugins/atlas/icon?v=1'),
      entry('borealis', 'Borealis Registry', 'package', 'blue'),
      entry('delta-vault', 'Delta Vault', 'lock', 'purple'),
    ];
    return {
      getSnapshot: () => entries,
      subscribe: () => () => undefined,
    } as unknown as PluginSource;
  };

  const IMAGE = '/_/plugins/atlas/icon?v=1';
  /** What a mark draws: the plugin's image, or its glyph. */
  const drawnBy = (scope: Element | null | undefined): string =>
    scope?.querySelector('img')?.getAttribute('src') ??
    scope?.querySelector('svg')?.getAttribute('data-ov-glyph') ??
    'nothing';
  const sheetOf = (title: string): HTMLElement => screen.getByRole('dialog', { name: title });

  it('draws each plugin in the Plugin column by the mark the rail draws for it: its own image where the host serves one, else its glyph', async () => {
    plugins = marked();
    await drawn();
    const list = document.querySelector<HTMLElement>('[data-cu-part="list"]');
    expect(list).not.toBeNull();
    const markOf = (name: string): Element | null | undefined =>
      within(list!)
        .getAllByText(name)[0]
        ?.parentElement?.querySelector('[data-cu-part="plugin-mark"]');
    expect(drawnBy(markOf('Atlas Deploy'))).toBe(IMAGE);
    expect(drawnBy(markOf('Borealis Registry'))).toBe('package');
    expect(drawnBy(markOf('Delta Vault'))).toBe('lock');
  });

  it("draws a plugin the window does not list by a key and never by the host's package, and never fails for it", async () => {
    await drawn();
    const first = document.querySelector('[data-cu-part="list"] [data-cu-part="plugin-mark"]');
    expect(drawnBy(first)).toBe('key-round');
  });

  it('draws a plugin that has no interface by what its manifest declares: the image the host serves for it, else its glyph where the kit has it, else the key, in the list, the filter and the detail', async () => {
    // The window's plugin store lists none of them: a backend with no interface has no entry there.
    const declared = filled(NOW);
    const world: World = {
      ...declared,
      plugins: declared.plugins.map((plugin) => {
        switch (plugin.id) {
          case 'atlas':
            return { ...plugin, icon: 'LuVault', iconUrl: IMAGE };
          case 'borealis':
            return { ...plugin, icon: 'LuLock' };
          default:
            return { ...plugin, icon: 'LuNoSuchGlyph' };
        }
      }),
    };
    await drawn(world);
    const list = document.querySelector<HTMLElement>('[data-cu-part="list"]');
    const markOf = (name: string): Element | null | undefined =>
      within(list!)
        .getAllByText(name)[0]
        ?.parentElement?.querySelector('[data-cu-part="plugin-mark"]');
    expect(drawnBy(markOf('Atlas Deploy'))).toBe(IMAGE);
    expect(drawnBy(markOf('Borealis Registry'))).toBe('lock');
    expect(drawnBy(markOf('Delta Vault'))).toBe('key-round');
    press('Show details of ci-token');
    expect(drawnBy(detailOf().querySelector('[data-ov-part="header"] [data-ov-part="icon"]'))).toBe(
      IMAGE,
    );
    press('Add filter');
    fireEvent.click(
      document.querySelector<HTMLButtonElement>('button[data-ov-filter-section="plugin"]')!,
    );
    const editor = screen.getByRole('group', { name: 'Plugin values' });
    expect(
      drawnBy(within(editor).getByRole('checkbox', { name: 'Atlas Deploy' }).closest('label')),
    ).toBe(IMAGE);
  });

  it("draws a plugin the window's store lists by the mark of the rail, whatever its manifest declares", async () => {
    plugins = marked();
    const declared = filled(NOW);
    await drawn({
      ...declared,
      plugins: declared.plugins.map((plugin) =>
        plugin.id === 'delta-vault'
          ? { ...plugin, icon: 'LuLock', iconUrl: '/_/plugins/delta-vault/icon?v=9' }
          : plugin,
      ),
    });
    const list = document.querySelector<HTMLElement>('[data-cu-part="list"]');
    const markOf = (name: string): Element | null | undefined =>
      within(list!)
        .getAllByText(name)[0]
        ?.parentElement?.querySelector('[data-cu-part="plugin-mark"]');
    expect(drawnBy(markOf('Delta Vault'))).toBe('lock');
  });

  it("draws a plugin that ships no image and names no glyph by a key, never by the host's package, and falls back to the same key when its image cannot be loaded", async () => {
    const entries = [
      {
        id: 'delta-vault',
        name: 'Delta Vault',
        phase: 'ready',
        contribution: { plugin: { name: 'Delta Vault' } },
      },
      {
        id: 'atlas',
        name: 'Atlas Deploy',
        phase: 'ready',
        iconUrl: IMAGE,
        contribution: { plugin: { name: 'Atlas Deploy' } },
      },
    ];
    plugins = {
      getSnapshot: () => entries,
      subscribe: () => () => undefined,
    } as unknown as PluginSource;
    await drawn();
    const list = document.querySelector<HTMLElement>('[data-cu-part="list"]');
    const markOf = (name: string): Element | null | undefined =>
      within(list!)
        .getAllByText(name)[0]
        ?.parentElement?.querySelector('[data-cu-part="plugin-mark"]');
    expect(drawnBy(markOf('Delta Vault'))).toBe('key-round');
    expect(drawnBy(markOf('Atlas Deploy'))).toBe(IMAGE);
    fireEvent.error(markOf('Atlas Deploy')!.querySelector('img')!);
    expect(drawnBy(markOf('Atlas Deploy'))).toBe('key-round');
  });

  it('draws the plugin by the same mark in the header of the detail and among its facts, and says the type by its title and its glyph', async () => {
    plugins = marked();
    await drawn();
    press('Show details of ci-token');
    const detail = detailOf();
    expect(drawnBy(detail.querySelector('[data-ov-part="header"] [data-ov-part="icon"]'))).toBe(
      IMAGE,
    );
    expect(drawnBy(within(detail).getByText('Plugin', { selector: 'dt' }).nextElementSibling)).toBe(
      IMAGE,
    );
    const type = within(detail).getByText('Type', { selector: 'dt' }).nextElementSibling;
    expect(type?.textContent).toBe('Bearer token');
    expect(drawnBy(type)).toBe('key-round');
    expect(
      within(detail)
        .getAllByRole('heading', { level: 3 })
        .map((heading) => heading.textContent),
    ).toEqual(['Details', 'Used by']);
  });

  it("lays the detail's actions out as one group whose buttons are apart", async () => {
    await drawn();
    press('Show details of ci-token');
    const actions = within(detailOf()).getByRole('group', { name: 'Actions' });
    expect([...actions.querySelectorAll('button')].map((button) => button.textContent)).toEqual([
      'Bind',
      'Replace values',
      'Rename credential',
      'Delete',
    ]);
    expect(actions).toHaveAttribute('data-cu-part', 'actions');
  });

  it('offers the Plugin filter as a choice of the plugins the rows are of, each with its mark', async () => {
    plugins = marked();
    await drawn();
    press('Add filter');
    fireEvent.click(
      document.querySelector<HTMLButtonElement>('button[data-ov-filter-section="plugin"]')!,
    );
    const editor = screen.getByRole('group', { name: 'Plugin values' });
    const optionOf = (name: string): Element | null =>
      within(editor).getByRole('checkbox', { name }).closest('label');
    expect(drawnBy(optionOf('Atlas Deploy'))).toBe(IMAGE);
    expect(drawnBy(optionOf('Borealis Registry'))).toBe('package');
    expect(drawnBy(optionOf('Delta Vault'))).toBe('lock');
    expect(
      within(editor)
        .getAllByRole('checkbox')
        .map((box) => box.closest('label')?.textContent),
    ).toEqual(['Atlas Deploy', 'Borealis Registry', 'Delta Vault']);
  });

  it("says whose a type is that no kind is for, by the plugin's mark and name, so that a plugin's type titled like a built-in one does not read as it", async () => {
    plugins = marked();
    const SAME_TITLE: WireDeclarations = {
      reason: '',
      maxLabelBytes: 256,
      types: [
        {
          id: 'core.aws-credentials/v1',
          origin: 'core',
          owner: '',
          title: 'AWS credentials',
          fields: [],
        },
        {
          id: 'atlas.aws/v1',
          origin: 'plugin',
          owner: 'atlas',
          title: 'AWS credentials',
          fields: [],
        },
      ],
    };
    await drawn({ ...filled(NOW), declarations: { atlas: SAME_TITLE } });
    press('New credential');
    await flush();
    const sheet = sheetOf('New credential');
    // The SDK's type is the catalog's kinds, titled as the catalog titles them; the plugin's own is a card of its own, with its plugin's mark and name.
    const own = within(sheet).getByRole('radio', { name: 'AWS credentials' });
    expect(own).toHaveAccessibleDescription('From Atlas Deploy');
    expect(drawnBy(own)).toBe(IMAGE);
    expect(within(sheet).getAllByRole('radio', { name: 'AWS credentials' })).toHaveLength(1);
    expect(within(sheet).getByRole('radio', { name: 'AWS access keys' })).toBeInTheDocument();
  });
});

describe('the detail after a lease failure, and after a choice made in it', () => {
  const world = (failure: 'unavailable'): World => ({
    status: USABLE,
    plugins: [
      { id: 'atlas', name: 'Atlas Deploy', running: true },
      { id: 'delta-vault', name: 'Delta Vault', running: true },
    ],
    credentials: {
      atlas: [
        issued({
          id: 'cr-recipe',
          label: 'nightly job',
          lease: { state: 'idle', failure },
          inputs: { login: 'cr-login' },
        }),
      ],
      'delta-vault': [stored({ id: 'cr-login', label: 'vault login' })],
    },
    bindings: { atlas: [], 'delta-vault': [] },
  });

  it('says what a failure the lease reports means even where the state needs no attention', async () => {
    await drawn(world('unavailable'));
    press('Show details of nightly job');
    expect(
      within(detailOf()).getByText('The issuer failed or did not answer. Omniview tries again.'),
    ).toBeInTheDocument();
  });

  it('moves the focus to the detail when a credential is chosen in it, so that it is not left on a control that went', async () => {
    await drawn(world('unavailable'));
    press('Show details of nightly job');
    fireEvent.click(
      within(
        within(detailOf()).getByRole('list', { name: 'Credentials this credential reads' }),
      ).getByRole('button'),
    );
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'vault login' }),
    ).toBeInTheDocument();
    expect(document.activeElement).toBe(detailOf());
  });
});

describe('binding a credential to a slot of a connection', () => {
  const sheetOf = (title: string): HTMLElement => screen.getByRole('dialog', { name: title });
  const asked = (twin: Twin, name: 'bind' | 'unbind') =>
    twin.calls.filter((call) => call.name === name);
  const boxOf = (sheet: HTMLElement, field: RegExp): HTMLSelectElement =>
    within(sheet).getByRole<HTMLSelectElement>('combobox', { name: field });
  /** The list of a select whose options carry marks: opened, it stands in the top layer. */
  const listOf = (box: HTMLElement): HTMLElement => {
    fireEvent.click(box);
    return screen.getByRole('listbox');
  };
  const isNative = (box: HTMLElement): boolean => box instanceof HTMLSelectElement;
  const offered = (sheet: HTMLElement, field: RegExp): readonly string[] => {
    const box = boxOf(sheet, field);
    if (isNative(box)) {
      return within(box)
        .getAllByRole<HTMLOptionElement>('option')
        .filter((option) => option.value !== '')
        .map((option) => option.textContent ?? '');
    }

    const names = within(listOf(box))
      .getAllByRole('option')
      .map((option) => option.getAttribute('aria-label') ?? option.textContent ?? '');
    fireEvent.click(box);
    return names;
  };
  const choose = (sheet: HTMLElement, field: RegExp, label: string): void => {
    const box = boxOf(sheet, field);
    if (isNative(box)) {
      fireEvent.change(box, {
        target: {
          value: within(box).getByRole<HTMLOptionElement>('option', { name: label }).value,
        },
      });
    } else {
      fireEvent.click(within(listOf(box)).getByRole('option', { name: label }));
    }
  };

  const openBind = async (credential: string): Promise<HTMLElement> => {
    press(`Show details of ${credential}`);
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Bind' }));
    await flush();
    return sheetOf('Bind credential');
  };

  const openUse = async (
    credential: string,
    control: string,
    title: string,
  ): Promise<HTMLElement> => {
    press(`Show details of ${credential}`);
    fireEvent.click(within(detailOf()).getByRole('button', { name: control }));
    await flush();
    return sheetOf(title);
  };

  const confirm = async (sheet: HTMLElement, name: string): Promise<void> => {
    fireEvent.click(within(sheet).getByRole('button', { name }));
    await flush();
  };

  /** The refusal a sheet says in its own words: the host's sentence under the title of what was asked. */
  const refusedIn = (sheet: HTMLElement): HTMLElement | null =>
    sheet.querySelector<HTMLElement>('[data-cu-part="refused"]');

  const usedBy = () => within(detailOf()).getByRole('list', { name: 'What uses this credential' });

  it('is offered for a credential the host can read, an issued one too, and for no record it cannot read, no binding whose credential is gone and no damaged record', async () => {
    await drawn();
    for (const name of ['ci-token', 'deploy token']) {
      press(`Show details of ${name}`);
      expect(within(detailOf()).getByRole('button', { name: 'Bind' })).toBeInTheDocument();
    }

    for (const name of [
      'Unreadable credential',
      'Damaged credential',
      'Missing credential',
      'Damaged binding record',
    ]) {
      press(`Show details of ${name}`);
      expect(within(detailOf()).queryByRole('button', { name: 'Bind' })).toBeNull();
    }
  });

  it('offers the connections of the plugin by name and only the slots that take the type, and holds no connection key anywhere in its markup', async () => {
    await drawn();
    const sheet = await openBind('dev-login');
    expect(offered(sheet, /^Connection/)).toEqual([
      'Production',
      'Staging',
      'Review apps',
      'Sandbox',
    ]);
    expect(offered(sheet, /^Slot/)).toEqual(['api']);
    expect(document.body.innerHTML).not.toMatch(/(production|staging|review|sandbox|registry)"/);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    const again = await openBind('ci-token');
    expect(offered(again, /^Slot/)).toEqual(['api', 'deploy']);
  });

  it('says of a binding of a built-in that it is used from now on', async () => {
    const world = filled(NOW);
    const { notices } = await drawn({
      ...world,
      plugins: world.plugins.map((plugin) =>
        plugin.id === 'atlas' ? { ...plugin, builtin: true } : plugin,
      ),
    });
    const sheet = await openBind('ci-token');
    choose(sheet, /^Connection/, 'Review apps');
    choose(sheet, /^Slot/, 'deploy');
    await confirm(sheet, 'Bind');
    expect(told(notices)).toEqual(['success Bound: The connection uses it from now on.']);
  });

  it('binds at the next start unless the person chooses otherwise: Now is off for a connection that does not run, the host is asked once with what was chosen, and a short confirmation says how it ended while the list and the detail stay', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openBind('ci-token');
    // Nothing is chosen yet.
    expect(within(sheet).getByRole('button', { name: 'Bind' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    // A slot that holds nothing: the button says Bind, and nothing is said of what it holds.
    choose(sheet, /^Connection/, 'Review apps');
    choose(sheet, /^Slot/, 'deploy');
    expect(sheet.querySelector('[data-cu-part="holds"]')).toBeNull();
    const now = within(sheet).getByRole('radio', { name: 'Now' });
    expect(now).toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(now);
    expect(within(sheet).getByRole('radio', { name: 'At next start' })).toBeChecked();
    expect(
      within(sheet).queryByText('Stops the connection and starts it again on this credential.'),
    ).toBeNull();
    await confirm(sheet, 'Bind');
    expect(asked(twin, 'bind')).toMatchObject([
      {
        plugin: 'atlas',
        connection: 'review',
        slot: 'deploy',
        credential: 'cr-ci-token',
        apply: 'next-start',
      },
    ]);
    expect(screen.queryByRole('dialog', { name: 'Bind credential' })).toBeNull();
    expect(told(notices)).toEqual(['success Bound: The connection uses it from its next start.']);
    expect(panelOf()).toBeNull();
    expect(screen.getByRole('complementary', { name: 'Credential details' })).toBeInTheDocument();
    expect(labels()).toHaveLength(16);
    press('Show details of ci-token');
    expect(usedBy()).toHaveTextContent('Review apps');
    expect(document.body.innerHTML).not.toMatch(/(production|staging|review|sandbox|registry)"/);
  });

  it('applies now only for a connection that runs and only when the person chooses it: it says it restarts the connection, goes back to the next start with another connection, and asks the host to restart', async () => {
    const { twin, notices } = await drawn();
    twin.set({ running: [['atlas', 'production']] });
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Production');
    const warning = 'Stops the connection and starts it again on this credential.';
    expect(within(sheet).getByRole('radio', { name: 'Now' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(sheet).queryByText(warning)).toBeNull();
    fireEvent.click(within(sheet).getByRole('radio', { name: 'Now' }));
    expect(within(sheet).getByText(warning)).toBeInTheDocument();
    choose(sheet, /^Connection/, 'Staging');
    expect(within(sheet).getByRole('radio', { name: 'At next start' })).toBeChecked();
    expect(within(sheet).queryByText(warning)).toBeNull();
    choose(sheet, /^Connection/, 'Production');
    expect(within(sheet).getByRole('radio', { name: 'At next start' })).toBeChecked();
    fireEvent.click(within(sheet).getByRole('radio', { name: 'Now' }));
    await confirm(sheet, 'Bind');
    expect(asked(twin, 'bind')).toMatchObject([{ connection: 'production', apply: 'now' }]);
    expect(told(notices)).toEqual([
      'success Restarted: dev-login replaced ci-token. The connection restarted.',
    ]);
  });

  it("says a restart that failed in a short confirmation, saved but not started, with why in the page's words", async () => {
    const { twin, notices } = await drawn();
    twin.set({
      running: [['atlas', 'production']],
      restarts: { 'atlas/production': 'CREDENTIAL_TARGET_MISMATCH' },
    });
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Production');
    fireEvent.click(within(sheet).getByRole('radio', { name: 'Now' }));
    await confirm(sheet, 'Bind');
    expect(told(notices)).toEqual([
      "warning Saved, but it didn't start: Approved for another server. dev-login replaced ci-token.",
    ]);
  });

  it("says the host's refusal in the sheet with the host's own sentence, which stays open with what was chosen, tells the window nothing and leaves the list as it was", async () => {
    const { twin, notices } = await drawn();
    twin.fail(
      'bind',
      'atlas',
      refusal(
        'omniview:validation',
        'CREDENTIAL_BINDING_TYPE_MISMATCH',
        422,
        'The slot does not take a credential of this type.',
      ),
    );
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    await confirm(sheet, 'Bind');
    expect(refusedIn(sheet)).toHaveTextContent(
      "Couldn't bind The slot does not take a credential of this type.",
    );
    expect(sheetOf('Bind credential')).toBe(sheet);
    expect(told(notices)).toEqual([]);
    expect(panelOf()).toBeNull();
    expect(labels()).toHaveLength(16);
  });

  it('gives way to the store when the store is what refused: a locked store is the main area, and is not said as a change that failed', async () => {
    const { twin } = await drawn();
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    twin.set({ status: unusable('custody-locked', 'retry') });
    await confirm(sheet, 'Bind');
    expect(panelOf()).toHaveTextContent('Keychain lockedUnlock it, then try again.Try again');
    expect(panelOf()).not.toHaveTextContent("Couldn't bind");
  });

  it('changes the credential of a slot from the line of its connection: only what the slot takes is offered, an issued credential too, the bound one is chosen, and the host is asked once', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
    expect(within(sheet).getByText('Production')).toBeInTheDocument();
    expect(offered(sheet, /^Credential/)).toEqual([
      'archive token \u00b7 Issuer unavailable',
      'audit token \u00b7 Expired',
      'build token',
      'ci-token',
      'deploy token',
      'dev-login',
      'mesh client certificate \u00b7 Needs attention',
      'nightly job \u00b7 Idle',
      'preview token \u00b7 Requesting',
      'release token \u00b7 Needs attention',
    ]);
    expect(boxOf(sheet, /^Credential/).value).toBe('cr-ci-token');
    choose(sheet, /^Credential/, 'dev-login');
    await confirm(sheet, 'Bind');
    expect(asked(twin, 'bind')).toMatchObject([
      {
        plugin: 'atlas',
        connection: 'production',
        slot: 'api',
        credential: 'cr-dev-login',
        apply: 'next-start',
      },
    ]);
    expect(told(notices)).toEqual([
      'success Replaced: dev-login replaces ci-token from its next start.',
    ]);
    const deploy = await openUse(
      'deploy token',
      'Change Production, slot deploy',
      'Bind credential',
    );
    expect(offered(deploy, /^Credential/)).not.toContain('dev-login');
    expect(offered(deploy, /^Credential/)).not.toContain(
      'mesh client certificate \u00b7 Needs attention',
    );
    expect(offered(deploy, /^Credential/)).toContain('ci-token');
  });

  it('clears a slot from the line of its connection: the sheet says what it clears, and the host is asked once to clear it', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openUse('ci-token', 'Clear Staging, slot api', 'Clear credential');
    expect(within(sheet).getByText('Staging')).toBeInTheDocument();
    expect(within(sheet).getByText('api')).toBeInTheDocument();
    expect(within(sheet).getByText('ci-token', { selector: 'dd, dd *' })).toBeInTheDocument();
    await confirm(sheet, 'Clear');
    expect(asked(twin, 'unbind')).toMatchObject([
      { plugin: 'atlas', connection: 'staging', slot: 'api', apply: 'next-start' },
    ]);
    expect(told(notices)).toEqual([
      'success Cleared: The connection has none from its next start.',
    ]);
    press('Show details of ci-token');
    expect(usedBy()).not.toHaveTextContent('Staging');
    expect(usedBy()).toHaveTextContent('Production');
  });

  it("clears what no credential can be bound to: a binding whose credential is gone, and a damaged record of a connection's bindings, which has no slot to change", async () => {
    const { twin } = await drawn();
    press('Show details of Missing credential');
    expect(
      within(detailOf()).getByRole('button', { name: 'Change Unlisted connection, slot api' }),
    ).toBeInTheDocument();
    fireEvent.click(
      within(detailOf()).getByRole('button', { name: 'Clear Unlisted connection, slot api' }),
    );
    await flush();
    await confirm(sheetOf('Clear credential'), 'Clear');
    expect(labels()).not.toContain('Missing credential');
    press('Show details of Damaged binding record');
    expect(within(detailOf()).queryByRole('button', { name: /^Change/ })).toBeNull();
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Clear Sandbox' }));
    await flush();
    await confirm(sheetOf('Clear credential'), 'Clear');
    expect(labels()).not.toContain('Damaged binding record');
    expect(asked(twin, 'unbind')).toMatchObject([
      { connection: 'legacy', slot: 'api' },
      { connection: 'sandbox', slot: '' },
    ]);
  });

  it('asks the host for nothing when the person cancels, and says why it cannot bind when no slot takes the type', async () => {
    const { twin } = await drawn();
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog', { name: 'Bind credential' })).toBeNull();
    expect(asked(twin, 'bind')).toEqual([]);
    const none = await openBind('vault login');
    expect(within(none).getByRole('button', { name: 'Bind' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(none).getByRole('button', { name: 'Bind' })).toHaveAccessibleDescription(
      'No slot of this plugin takes this type.',
    );
    expect(asked(twin, 'bind')).toEqual([]);
  });

  const targetChanged = FILLED_CONNECTIONS.map((entry) =>
    entry.key === 'production'
      ? connection('atlas', 'production', 'Production', 'failed', 'CREDENTIAL_TARGET_MISMATCH')
      : entry,
  );
  const holds = (sheet: HTMLElement): string | null =>
    sheet.querySelector('[data-cu-part="holds"]')?.textContent ?? null;
  const movedOf = (sheet: HTMLElement): string | null =>
    sheet.querySelector('[data-cu-part="moved"]')?.textContent ?? null;

  it('says what a bind replaces beside its button, which keeps its one name: a slot that is bound is taken off its credential, which the person is told, and so is a binding whose credential cannot be read', async () => {
    await drawn();
    const sheet = await openBind('dev-login');
    expect(holds(sheet)).toBeNull();
    choose(sheet, /^Connection/, 'Production');
    expect(holds(sheet)).toBe('Replaces ci-token');
    expect(within(sheet).getByRole('button', { name: 'Bind' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(sheet).queryByRole('button', { name: 'Replace' })).toBeNull();
    choose(sheet, /^Connection/, 'Review apps');
    expect(holds(sheet)).toBe('Replaces build token');
    choose(sheet, /^Connection/, 'Sandbox');
    expect(holds(sheet)).toBe("Replaces a credential Omniview can't read");
    expect(within(sheet).getByRole('button', { name: 'Bind' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(sheet).queryByRole('button', { name: 'Replace' })).toBeNull();
  });

  it('names both credentials when the bind that replaced one is done, and the host is asked once with the credential the person chose', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    await confirm(sheet, 'Bind');
    expect(asked(twin, 'bind')).toMatchObject([
      {
        plugin: 'atlas',
        connection: 'staging',
        slot: 'api',
        credential: 'cr-dev-login',
        apply: 'next-start',
      },
    ]);
    expect(told(notices)).toEqual([
      'success Replaced: dev-login replaces ci-token from its next start.',
    ]);
    press('Show details of dev-login');
    expect(usedBy()).toHaveTextContent('Staging');
  });

  it('does not bind the credential a slot holds already, and says so, and does not change a slot to it', async () => {
    const { twin } = await drawn();
    const sheet = await openBind('ci-token');
    choose(sheet, /^Connection/, 'Production');
    choose(sheet, /^Slot/, 'api');
    expect(holds(sheet)).toBe('Already bound to this credential.');
    const bind = within(sheet).getByRole('button', { name: 'Bind' });
    expect(bind).toHaveAttribute('aria-disabled', 'true');
    expect(bind).toHaveAccessibleDescription('It is bound to this credential already.');
    fireEvent.click(bind);
    await flush();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    const change = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
    expect(within(change).getByRole('button', { name: 'Bind' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(change).getByRole('button', { name: 'Bind' })).toHaveAccessibleDescription(
      'It is bound to this credential already.',
    );
    choose(change, /^Credential/, 'dev-login');
    expect(within(change).getByRole('button', { name: 'Bind' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    choose(change, /^Credential/, 'ci-token');
    expect(within(change).getByRole('button', { name: 'Bind' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(asked(twin, 'bind')).toEqual([]);
  });

  it('names the sheet of a slot that holds a credential as it names Bind, with one button, and says beside it what the bind replaces, as Bind does', async () => {
    await drawn();
    const change = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
    expect(within(change).queryByRole('button', { name: 'Change' })).toBeNull();
    expect(within(change).getByRole('button', { name: 'Bind' })).toBeInTheDocument();
    // It opens on the credential the slot holds, as Bind does once its slot is chosen: nothing to replace by it yet.
    expect(holds(change)).toBe('Already bound to this credential.');
    choose(change, /^Credential/, 'dev-login');
    expect(holds(change)).toBe('Replaces ci-token');
    fireEvent.click(within(change).getByRole('button', { name: 'Cancel' }));
    const clear = await openUse('ci-token', 'Clear Production, slot api', 'Clear credential');
    expect(within(clear).getByRole('button', { name: 'Clear' })).toBeInTheDocument();
  });

  it('offers a new issued credential, and no Ask again, for a recipe whose input was deleted though nothing asked the host for its lease', async () => {
    const base = filled(NOW);
    await drawn({
      ...base,
      credentials: {
        ...base.credentials,
        atlas: [
          ...(base.credentials.atlas ?? []),
          issued({
            id: 'cr-never',
            label: 'never asked',
            lease: { state: 'idle' },
            inputs: { login: 'cr-vault-deleted' },
          }),
        ],
      },
    });
    press('Show details of never asked');
    expect(
      within(detailOf()).getByRole('button', { name: 'New issued credential' }),
    ).toBeInTheDocument();
    expect(within(detailOf()).queryByRole('button', { name: 'Ask again' })).toBeNull();
    expect(
      within(detailOf()).getByText(/was deleted\. Make a new issued credential\./),
    ).toBeInTheDocument();
  });

  it('approves what the host refused a connection for, which is binding the credential it uses again (the host counts that as the approval): the line beside the button says it, from the bind and from the change, and the host is asked once each', async () => {
    const { twin } = await drawn(filled(NOW), targetChanged);
    const sheet = await openBind('ci-token');
    choose(sheet, /^Connection/, 'Production');
    choose(sheet, /^Slot/, 'api');
    expect(holds(sheet)).toBe('Approves the server this connection reports now.');
    expect(within(sheet).queryByRole('button', { name: 'Approve' })).toBeNull();
    await confirm(sheet, 'Bind');
    expect(asked(twin, 'bind')).toMatchObject([
      { connection: 'production', slot: 'api', credential: 'cr-ci-token' },
    ]);
    const change = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
    expect(holds(change)).toBe('Approves the server this connection reports now.');
    await confirm(change, 'Bind');
    expect(asked(twin, 'bind')).toHaveLength(2);
    expect(asked(twin, 'bind')[1]).toMatchObject({
      connection: 'production',
      slot: 'api',
      credential: 'cr-ci-token',
    });
  });

  it('follows the window as it says a connection starts or stops while a Change is open: Now is offered once Staging runs, and withdrawn, with the next start chosen again, when it stops', async () => {
    const { connections } = await drawn();
    const sheet = await openUse('ci-token', 'Change Staging, slot api', 'Bind credential');
    const now = (): HTMLElement => within(sheet).getByRole('radio', { name: 'Now' });
    expect(now()).toHaveAttribute('aria-disabled', 'true');
    act(() => {
      connections.set(
        FILLED_CONNECTIONS.map((entry) =>
          entry.key === 'staging' ? connection('atlas', 'staging', 'Staging', 'connected') : entry,
        ),
      );
    });
    expect(now()).not.toHaveAttribute('aria-disabled', 'true');
    fireEvent.click(now());
    expect(now()).toBeChecked();
    act(() => {
      connections.set(FILLED_CONNECTIONS);
    });
    expect(now()).toHaveAttribute('aria-disabled', 'true');
    expect(within(sheet).getByRole('radio', { name: 'At next start' })).toBeChecked();
  });

  it('takes its change back by Cancel while the host has not answered, as while it asks a person: nothing is bound, and the sheet goes once the call has ended', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    twin.hold('bind');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Bind' }));
    await flush();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await flush();
    expect(screen.queryByRole('dialog', { name: 'Bind credential' })).toBeNull();
    twin.release('bind');
    await flush();
    expect(told(notices)).toEqual([]);
  });

  it('says that it was bound when the yes came before the Cancel did', async () => {
    const { twin, notices } = await drawn();
    const bind = twin.client.bind;
    vi.spyOn(twin.client, 'bind').mockImplementation(
      async (plugin, connection, slot, credential, apply, signal) => {
        await bind(plugin, connection, slot, credential, apply);
        return new Promise((_, reject) => {
          signal?.addEventListener('abort', () => {
            reject(new Error('cancelled'));
          });
        });
      },
    );
    const sheet = await openBind('dev-login');
    choose(sheet, /^Connection/, 'Staging');
    fireEvent.click(within(sheet).getByRole('button', { name: 'Bind' }));
    await flush();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
    await flush();
    expect(screen.queryByRole('dialog', { name: 'Bind credential' })).toBeNull();
    expect(told(notices)).toEqual([
      'success Replaced: dev-login replaces ci-token from its next start.',
    ]);
  });

  it('gives the focus back to the control a sheet was opened from, though a click does not focus a button on a Mac: Bind, Change and Clear', async () => {
    await drawn();
    for (const [credential, control, title] of [
      ['dev-login', 'Bind', 'Bind credential'],
      ['ci-token', 'Change Production, slot api', 'Bind credential'],
      ['ci-token', 'Clear Staging, slot api', 'Clear credential'],
    ] as const) {
      press(`Show details of ${credential}`);
      const opener = within(detailOf()).getByRole('button', { name: control });
      fireEvent.click(opener);
      await flush();
      fireEvent.click(within(sheetOf(title)).getByRole('button', { name: 'Cancel' }));
      await flush();
      expect(opener).toHaveFocus();
    }
  });

  it('leaves the focus with the control a bind was opened from once it is made, since the list and the detail stay', async () => {
    await drawn();
    const sheet = await openBind('ci-token');
    const opener = within(detailOf()).getByRole('button', { name: 'Bind' });
    choose(sheet, /^Connection/, 'Review apps');
    choose(sheet, /^Slot/, 'deploy');
    await confirm(sheet, 'Bind');
    expect(opener).toHaveFocus();
  });

  describe('a slot that another window changed while the sheet was open', () => {
    /** What another window does reaches this one as the host's event: the plugin's bindings are read again after the burst. */
    const otherWindow = async (
      timers: ManualClock,
      change: () => Promise<unknown>,
    ): Promise<void> => {
      await act(async () => {
        await change();
        timers.fire(COALESCE_MS);
      });
      await flush();
    };

    it('is said to have changed and is not changed over: the Change opened on ci-token is refused once another window bound the slot to dev-login, and nothing is asked of the host', async () => {
      const { twin, clock: timers } = await drawn();
      const sheet = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
      choose(sheet, /^Credential/, 'deploy token');
      expect(movedOf(sheet)).toBeNull();
      expect(within(sheet).getByRole('button', { name: 'Bind' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
      await otherWindow(timers, async () =>
        twin.client.bind('atlas', 'production', 'api', 'cr-dev-login', 'next-start'),
      );
      expect(movedOf(sheet)).toBe('Changed meanwhile. Now: dev-login.');
      const change = within(sheet).getByRole('button', { name: 'Bind' });
      expect(change).toHaveAttribute('aria-disabled', 'true');
      expect(change).toHaveAccessibleDescription('The slot changed meanwhile.');
      fireEvent.click(change);
      await flush();
      // The one call of a bind is the other window's.
      expect(asked(twin, 'bind')).toMatchObject([{ credential: 'cr-dev-login' }]);
      expect(asked(twin, 'bind')).toHaveLength(1);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
      press('Show details of dev-login');
      expect(usedBy()).toHaveTextContent('Production');
    });

    it('is refused with nothing is bound now when the other window cleared the slot, for a Clear as well', async () => {
      const { twin, clock: timers } = await drawn();
      const sheet = await openUse('ci-token', 'Clear Staging, slot api', 'Clear credential');
      expect(movedOf(sheet)).toBeNull();
      await otherWindow(timers, async () =>
        twin.client.unbind('atlas', 'staging', 'api', 'next-start'),
      );
      expect(movedOf(sheet)).toBe('Changed meanwhile. Nothing is bound now.');
      const clear = within(sheet).getByRole('button', { name: 'Clear' });
      expect(clear).toHaveAttribute('aria-disabled', 'true');
      expect(clear).toHaveAccessibleDescription('The slot changed meanwhile.');
      fireEvent.click(clear);
      await flush();
      expect(asked(twin, 'unbind')).toHaveLength(1);
    });

    it('is caught as the person confirms when this window has not heard of the change yet: the host is asked what the slot holds, the sheet stays open and says it changed, and nothing is changed', async () => {
      const { twin } = await drawn();
      const sheet = await openUse('ci-token', 'Change Production, slot api', 'Bind credential');
      choose(sheet, /^Credential/, 'deploy token');
      // The host's world changed and this window was told nothing: no event, no read.
      twin.set({
        bindings: {
          ...twin.world().bindings,
          atlas: [
            ...(twin.world().bindings.atlas ?? []).filter(
              (entry) => !(entry.connection === 'production' && entry.slot === 'api'),
            ),
            {
              connection: 'production',
              slot: 'api',
              credential: 'cr-dev-login',
              exists: true,
              status: 'ready',
              damaged: false,
            },
          ],
        },
      });
      expect(movedOf(sheet)).toBeNull();
      await confirm(sheet, 'Bind');
      expect(movedOf(sheet)).toBe('Changed meanwhile. Now: dev-login.');
      expect(screen.getByRole('dialog', { name: 'Bind credential' })).toBe(sheet);
      expect(asked(twin, 'bind')).toEqual([]);
      expect(panelOf()).toBeNull();
      expect(
        twin
          .world()
          .bindings.atlas?.find(
            (entry) => entry.connection === 'production' && entry.slot === 'api',
          )?.credential,
      ).toBe('cr-dev-login');
    });

    it('says what the slot holds now while a bind is being chosen, and names the credential it replaced as it was when the person confirmed', async () => {
      const { twin, clock: timers, notices } = await drawn();
      const sheet = await openBind('dev-login');
      choose(sheet, /^Connection/, 'Production');
      expect(holds(sheet)).toBe('Replaces ci-token');
      await otherWindow(timers, async () =>
        twin.client.bind('atlas', 'production', 'api', 'cr-active', 'next-start'),
      );
      expect(holds(sheet)).toBe('Replaces deploy token');
      await confirm(sheet, 'Bind');
      expect(told(notices)).toEqual([
        'success Replaced: dev-login replaces deploy token from its next start.',
      ]);
    });
  });
});

describe('the slots of each connection', () => {
  const sheetOf = (title: string): HTMLElement => screen.getByRole('dialog', { name: title });
  const asked = (twin: Twin, name: 'bind' | 'unbind') =>
    twin.calls.filter((call) => call.name === name);
  const slotsTable = () => screen.getByRole('region', { name: 'Connections' });
  const slotRows = () =>
    within(slotsTable())
      .queryAllByRole('button', { name: /^Show details of / })
      .map((button) => (button.getAttribute('aria-label') ?? '').replace('Show details of ', ''));
  const slotRow = (name: string) =>
    within(slotsTable())
      .getByRole('button', { name: `Show details of ${name}` })
      .closest<HTMLElement>('tr')!;
  const slotDetail = () => screen.getByRole('complementary', { name: 'Slot details' });

  const openSlots = async (
    world: World = filled(NOW),
    listed: readonly HostConnection[] = FILLED_CONNECTIONS,
  ): Promise<Drawn> => {
    const view = await drawn(world, listed);
    press('Connections');
    await flush();
    return view;
  };

  describe('a slot that nothing is bound to and the host suggests for', () => {
    // The role and the region hold what a view cleans and a call must not: a mark that turns the text around.
    const ROLE =
      'urn:acme:iam::123456789012:role/deploy/a-role-with-a-name-long-enough-that-a-row-would-cut-it';
    const REGION = 'eu\u202Ewest-1';
    const way = (over: Partial<WireSuggestion> = {}): WireSuggestion => ({
      action: 'create',
      reason: 'sign-in',
      credential: '',
      issuerPlugin: 'delta-vault',
      issuer: 'cluster',
      candidate: 'prod-profile',
      parameters: { cluster: 'payments', region: REGION, role: ROLE },
      holderPlugin: 'delta-vault',
      holderConnection: 'prod-profile',
      ...over,
    });
    /** A way whose settings the host takes: the twin refuses what is not printable, as the host does. */
    const CLEAN = way({ parameters: { cluster: 'payments', region: 'eu-west-1', role: ROLE } });
    const BIND_WAY = way({
      action: 'bind',
      reason: 'audience',
      credential: 'cr-ci-token',
      parameters: {},
      holderPlugin: '',
      holderConnection: '',
    });
    const suggesting = (ways: readonly WireSuggestion[] = [way()], leftOut = 0): World => ({
      ...filled(NOW),
      issuers: [
        {
          plugin: 'delta-vault',
          issuer: 'cluster',
          produces: 'core.bearer/v1',
          serving: true,
          reason: '',
          title: 'Cluster token',
          parameters: [
            { name: 'cluster', required: true, format: '', label: 'Cluster' },
            { name: 'region', required: true, format: '', label: 'Region' },
            { name: 'role', required: false, format: '', label: 'Role' },
          ],
          inputs: [],
        },
      ],
      candidates: {
        'delta-vault/cluster': [
          {
            key: 'prod-profile',
            type: 'core.bearer/v1',
            identityLabel: 'prod-profile',
            provenance: '',
            privilegeTier: null,
            targetClaims: [],
          },
        ],
      },
      suggestions: { 'atlas/review': [{ slot: 'deploy', ways, leftOut }] },
    });
    const WITH_HOLDER = [
      ...FILLED_CONNECTIONS,
      connection('delta-vault', 'prod-profile', 'Payments account'),
    ];
    const changes = (twin: Twin) =>
      twin.calls.filter(
        (call) => call.name === 'bind' || call.name === 'unbind' || call.name === 'createIssued',
      );
    /** The part of the page that shows a suggestion is loaded when it is first needed. */
    const loaded = async (): Promise<void> => {
      await act(async () => {
        await vi.dynamicImportSettled();
      });
      await flush();
    };

    /** The button of the way of a title. */
    const reviewOf = (title: string | RegExp) =>
      within(within(slotDetail()).getByRole('group', { name: title })).getByRole('button', {
        name: 'Review\u2026',
      });
    const through = () => reviewOf(/^Sign in through .+ Payments account$/);

    const openSuggested = async (world: World = suggesting()): Promise<Drawn> => {
      const view = await openSlots(world, WITH_HOLDER);
      press('Show details of Review apps, slot deploy');
      await loaded();
      return view;
    };

    it("says each way with the plugin's id, the connection, what it signs in as and every setting in full, and changes nothing until a person chooses", async () => {
      const { twin } = await openSuggested(suggesting([way(), BIND_WAY], 3));
      through();
      const detail = slotDetail();
      expect(reviewOf('Use ci-token')).toHaveAccessibleDescription('Use ci-token');
      for (const said of [
        /delta-vault/,
        'Payments account',
        'prod-profile',
        'payments',
        ROLE,
        'euwest-1',
      ]) {
        expect(within(detail).getAllByText(said).length).toBeGreaterThan(0);
      }

      expect(within(detail).getByText('3 more ways are not shown.')).toBeInTheDocument();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(changes(twin)).toEqual([]);
    });

    it("says that the plugins state a shared sign-in and that nobody checked it, the issuing plugin's id on every way, and calls no way the best", async () => {
      await openSuggested(suggesting([CLEAN, BIND_WAY]));
      const detail = slotDetail();
      expect(
        within(detail).getByText(
          'The plugins say that the two connections sign in alike. Omniview has not checked this.',
        ),
      ).toBeInTheDocument();
      expect(within(detail).getAllByText(/\(delta-vault\)$/)).toHaveLength(2);
      expect(detail.textContent).not.toMatch(/best|recommended|verified/i);
    });

    it('tells two credentials that differ by nothing else apart by their names, and counts a way it cannot name among those not shown', async () => {
      await openSuggested(
        suggesting(
          [
            BIND_WAY,
            { ...BIND_WAY, credential: 'cr-active' },
            { ...BIND_WAY, credential: 'cr-nobody-lists' },
          ],
          1,
        ),
      );
      expect(reviewOf('Use ci-token')).toBeInTheDocument();
      expect(reviewOf('Use deploy token')).toBeInTheDocument();
      expect(within(slotDetail()).getByText('2 more ways are not shown.')).toBeInTheDocument();
    });

    it('holds the place of the suggestions while the host is asked, and says where there are none and where they cannot be read', async () => {
      const { twin } = await openSlots(suggesting([]), WITH_HOLDER);
      twin.hold('suggestions');
      press('Show details of Review apps, slot deploy');
      await loaded();
      expect(within(slotDetail()).getByText('Reading suggestions\u2026')).toBeInTheDocument();
      await act(async () => {
        twin.release('suggestions');
      });
      await flush();
      expect(
        within(slotDetail()).getByText('Nothing is suggested for this slot.'),
      ).toBeInTheDocument();
      twin.fail('suggestions', 'atlas', new Error('no'));
      press('Show details of Production, slot api');
      press('Show details of Review apps, slot deploy');
      await loaded();
      expect(within(slotDetail()).getByText("Couldn't read suggestions.")).toBeInTheDocument();
    });

    it('opens nothing and chooses nothing where there is one way alone', async () => {
      const { twin } = await openSuggested();
      through();
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(changes(twin)).toEqual([]);
    });

    it('asks the host for nothing for a slot that is bound', async () => {
      const { twin } = await openSlots(suggesting(), WITH_HOLDER);
      press('Show details of Production, slot api');
      await flush();
      expect(twin.calls.filter((call) => call.name === 'suggestions')).toEqual([]);
    });

    const saysIn = (sheet: HTMLElement, text: string | RegExp) => within(sheet).getByText(text);
    const openWay = async (title: string | RegExp): Promise<HTMLElement> => {
      fireEvent.click(reviewOf(title));
      await loaded();
      return screen.getByRole('dialog');
    };

    it('fixes the credential in the sheet of a suggestion, which says it again with why, so that no other identity can be bound than the one shown', async () => {
      const { twin } = await openSuggested(suggesting([BIND_WAY]));
      const sheet = await openWay('Use ci-token');
      expect(within(sheet).queryByRole('combobox')).toBeNull();
      saysIn(sheet, 'ci-token');
      saysIn(sheet, 'Its issuer says it is for the server of this connection.');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Bind' }));
      await flush();
      expect(changes(twin)).toMatchObject([
        {
          name: 'bind',
          connection: 'review',
          slot: 'deploy',
          credential: 'cr-ci-token',
          apply: 'next-start',
        },
      ]);
    });

    it('says in the sheet that the sign-in is what the plugins state and was not checked', async () => {
      await openSuggested(suggesting([CLEAN]));
      saysIn(
        await openWay(/^Sign in through/),
        'The plugins say that the two connections sign in alike. Omniview has not checked this.',
      );
    });

    it('names a new credential after what it signs in as, and says where no role is set', async () => {
      await openSuggested(
        suggesting([CLEAN, way({ parameters: { cluster: 'payments', region: 'eu-west-1' } })]),
      );
      expect(within(slotDetail()).getByText('No role')).toBeInTheDocument();
      fireEvent.click(
        within(
          within(slotDetail()).getAllByRole('group', { name: /^Sign in through/ })[0],
        ).getByRole('button', { name: 'Review\u2026' }),
      );
      await loaded();
      const sheet = screen.getByRole('dialog');
      expect(within(sheet).getByRole('textbox', { name: /^Name/ })).toHaveValue(
        'prod-profile a-role-with-a-name-long-enough-that-a-row-would-cut-it eu-west-1 payments',
      );
    });

    it('does not offer a way whose setting would draw as nothing', async () => {
      await openSuggested(suggesting([way({ parameters: { role: 'deploy\u3164' } })]));
      expect(within(slotDetail()).queryByRole('button', { name: 'Review\u2026' })).toBeNull();
      expect(within(slotDetail()).getByText('1 more way is not shown.')).toBeInTheDocument();
    });

    it('binds nothing over a slot that was bound while the credential was being made, and says that one was made', async () => {
      const { twin } = await openSuggested(suggesting([CLEAN]));
      const sheet = await openWay(/^Sign in through/);
      twin.hold('createIssued');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      twin.set({
        bindings: {
          ...twin.world().bindings,
          atlas: [...(twin.world().bindings.atlas ?? []), bound('review', 'deploy', 'cr-ci-token')],
        },
      });
      await act(async () => {
        twin.release('createIssued');
      });
      await flush();
      saysIn(sheet, 'Changed meanwhile. Now: ci-token.');
      saysIn(sheet, 'A credential was created. It is not bound to this slot.');
      expect(changes(twin).map((call) => call.name)).toEqual(['createIssued']);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
      await flush();
      expect(document.activeElement).toBe(
        slotDetail().closest('[data-cu-part="detail"]') ?? slotDetail(),
      );
    });

    it('lets neither the name nor the longest lease be changed once the credential is made', async () => {
      const { twin } = await openSuggested(suggesting([CLEAN]));
      twin.fail(
        'bind',
        'atlas',
        refusal('omniview:validation', 'CREDENTIAL_GRANT_DENIED', 403, 'You did not allow it.'),
      );
      const sheet = await openWay(/^Sign in through/);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(within(sheet).getByRole('textbox', { name: /^Name/ })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
      expect(within(sheet).getByRole('combobox', { name: /^Longest lease/ })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
    });

    it('asks again when a person refreshes and when a plugin starts or stops, and shows what the host says then', async () => {
      const { twin, clock } = await openSuggested(suggesting([CLEAN]));
      twin.set({ suggestions: {} });
      press(/^Refresh/);
      await flush();
      expect(
        within(slotDetail()).getByText('Nothing is suggested for this slot.'),
      ).toBeInTheDocument();
      twin.set({ suggestions: suggesting([CLEAN]).suggestions });
      await act(async () => {
        twin.emitInventory();
        clock.fire(COALESCE_MS);
      });
      await flush();
      expect(through()).toBeInTheDocument();
    });

    it('cancels its request when the slot is left', async () => {
      const { twin } = await openSlots(suggesting(), WITH_HOLDER);
      twin.hold('suggestions');
      press('Show details of Review apps, slot deploy');
      await loaded();
      const pending = twin.pending();
      press('Show details of Production, slot api');
      await flush();
      expect(twin.pending()).toBe(pending - 1);
    });

    it('says that an issuer did not answer, and not that nothing is suggested', async () => {
      await openSuggested({
        ...suggesting(),
        suggestions: {
          'atlas/review': [{ slot: 'deploy', ways: [], leftOut: 0, unanswered: true }],
        },
      });
      expect(
        within(slotDetail()).getByText('An issuer did not answer. Refresh to ask again.'),
      ).toBeInTheDocument();
      expect(within(slotDetail()).queryByText('Nothing is suggested for this slot.')).toBeNull();
    });

    it('creates and binds what was shown once a person confirms', async () => {
      const { twin } = await openSuggested(suggesting([CLEAN]));
      fireEvent.click(through());
      await loaded();
      const sheet = sheetOf('New issued credential');
      expect(within(sheet).getByText(ROLE)).toBeInTheDocument();
      expect(within(sheet).getByText('delta-vault', { exact: false })).toBeInTheDocument();
      expect(changes(twin)).toEqual([]);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(changes(twin)).toMatchObject([
        {
          name: 'createIssued',
          plugin: 'atlas',
          issuer: 'cluster',
          candidate: 'prod-profile',
          parameters: { cluster: 'payments', region: 'eu-west-1', role: ROLE },
        },
        {
          name: 'bind',
          plugin: 'atlas',
          connection: 'review',
          slot: 'deploy',
          credential: 'issue-1',
          apply: 'next-start',
        },
      ]);
      expect(screen.queryByRole('dialog')).toBeNull();
    });

    it('cleans a setting for the view and sends the host the value exactly as it said it', async () => {
      const { twin } = await openSuggested();
      fireEvent.click(through());
      await loaded();
      const sheet = sheetOf('New issued credential');
      expect(within(sheet).getByText('euwest-1')).toBeInTheDocument();
      expect(sheet.textContent).not.toContain('\u202E');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(changes(twin)).toMatchObject([
        { name: 'createIssued', parameters: { region: REGION } },
      ]);
    });

    it('binds nothing when the credential cannot be created, and says why', async () => {
      const { twin } = await openSuggested();
      twin.fail(
        'createIssued',
        'atlas',
        refusal(
          'omniview:validation',
          'CREDENTIAL_CANDIDATE_INVALID',
          422,
          'The issuer does not offer that candidate.',
        ),
      );
      fireEvent.click(through());
      await loaded();
      const sheet = sheetOf('New issued credential');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(
        within(sheet).getByText('The issuer does not offer that candidate.'),
      ).toBeInTheDocument();
      expect(changes(twin).map((call) => call.name)).toEqual(['createIssued']);
    });

    it('does not create a second credential when the bind was refused and the person asks again', async () => {
      const { twin } = await openSuggested(suggesting([CLEAN]));
      twin.fail(
        'bind',
        'atlas',
        refusal('omniview:validation', 'CREDENTIAL_GRANT_DENIED', 403, 'You did not allow it.'),
      );
      fireEvent.click(through());
      await loaded();
      const sheet = sheetOf('New issued credential');
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(
        within(sheet).getByText('A credential was created. It is not bound to this slot.'),
      ).toBeInTheDocument();
      twin.fail('bind', 'atlas', undefined);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Bind' }));
      await flush();
      expect(changes(twin).map((call) => call.name)).toEqual(['createIssued', 'bind', 'bind']);
      expect(screen.queryByRole('dialog')).toBeNull();
    });

    it('creates nothing for a slot that was bound meanwhile', async () => {
      const { twin } = await openSuggested(suggesting([CLEAN]));
      fireEvent.click(through());
      await loaded();
      const sheet = sheetOf('New issued credential');
      // The host's world changed and this window was told nothing: no event, no read.
      twin.set({
        bindings: {
          ...twin.world().bindings,
          atlas: [...(twin.world().bindings.atlas ?? []), bound('review', 'deploy', 'cr-ci-token')],
        },
      });
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create and bind' }));
      await flush();
      expect(within(sheet).getByText('Changed meanwhile. Now: ci-token.')).toBeInTheDocument();
      expect(changes(twin)).toEqual([]);
    });
  });

  const credentialBox = (sheet: HTMLElement): HTMLSelectElement =>
    within(sheet).getByRole<HTMLSelectElement>('combobox', { name: /^Credential/ });

  it("opens on the credentials, goes between the two sides with the header's commands, and reads what each plugin declares once, whichever side is shown", async () => {
    const { twin } = await drawn();
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
    expect(
      twin.calls.filter((call) => call.name === 'declarations').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'delta-vault']);
    press('Connections');
    await flush();
    expect(slotsTable()).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Credentials' })).toBeNull();
    expect(
      twin.calls.filter((call) => call.name === 'declarations').map((call) => call.plugin),
    ).toEqual(['atlas', 'borealis', 'delta-vault']);
    press('Credentials');
    expect(tableOf()).toBeInTheDocument();
    expect(labels()).toHaveLength(16);
  });

  it("is taken back to the credentials by the page's own entry, the rail's key or the palette's command, which tell the page through the tab's memory since the tab does not move: what the list keeps there stays", async () => {
    const { page } = await openSlots();
    expect(slotsTable()).toBeInTheDocument();
    const memory = pageMemoryOf(tabs, 't1', () => true);
    // The list keeps its own things in the same memory (its search, its filters): a side written beside them leaves them.
    memory.write({ ...(memory.read() as Record<string, unknown>), search: 'kept' });
    act(() => {
      page.opened?.(tabs, 't1');
    });
    expect(tableOf()).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Connections' })).toBeNull();
    expect(memory.read()).toMatchObject({ view: 'credentials', search: 'kept' });
    // Pressed on the credentials, the key changes nothing: nothing is written.
    const before = memory.read();
    act(() => {
      page.opened?.(tabs, 't1');
    });
    expect(memory.read()).toBe(before);
    // The header's command goes to the connections again, and the key brings the page back each time.
    press('Connections');
    await flush();
    expect(slotsTable()).toBeInTheDocument();
    act(() => {
      page.opened?.(tabs, 't1');
    });
    expect(tableOf()).toBeInTheDocument();
  });

  it("lists every slot of every connection by name, what is bound to it and nothing for what is not, and draws no connection's key anywhere", async () => {
    await openSlots();
    expect(slotRows()).toEqual([
      'Main registry, slot login',
      'Production, slot api',
      'Production, slot deploy',
      'Review apps, slot api',
      'Review apps, slot deploy',
      'Sandbox',
      'Sandbox, slot api',
      'Sandbox, slot deploy',
      'Staging, slot api',
      'Staging, slot deploy',
      'Unlisted connection, slot api',
    ]);
    expect(within(slotRow('Production, slot api')).getByText('ci-token')).toBeInTheDocument();
    expect(within(slotRow('Production, slot api')).getByText('Ready')).toBeInTheDocument();
    expect(within(slotRow('Review apps, slot deploy')).getByText('Not bound')).toBeInTheDocument();
    expect(
      within(slotRow('Unlisted connection, slot api')).getByText('Missing'),
    ).toBeInTheDocument();
    expect(document.body.innerHTML).not.toMatch(/(production|staging|review|sandbox|legacy)/);
  });

  it('finds the slots nothing is bound to by the search', async () => {
    await openSlots();
    fireEvent.change(screen.getByRole('searchbox', { name: 'Search Connections' }), {
      target: { value: 'not bound' },
    });
    fireEvent.keyDown(screen.getByRole('searchbox', { name: 'Search Connections' }), {
      key: 'Enter',
    });
    expect(slotRows()).toEqual([
      'Review apps, slot deploy',
      'Sandbox, slot deploy',
      'Staging, slot deploy',
    ]);
  });

  it('binds a slot nothing is bound to from its detail: Choose offers what the slot takes, the host is asked once, and the main area says it is bound until Done', async () => {
    const { twin, notices } = await openSlots();
    press('Show details of Review apps, slot deploy');
    fireEvent.click(within(slotDetail()).getByRole('button', { name: 'Choose\u2026' }));
    await flush();
    const sheet = sheetOf('Bind credential');
    expect(within(sheet).getAllByText('Review apps').length).toBeGreaterThan(0);
    const offered = within(credentialBox(sheet))
      .getAllByRole<HTMLOptionElement>('option')
      .filter((option) => option.value !== '')
      .map((option) => option.textContent);
    expect(offered).toContain('ci-token');
    expect(offered).not.toContain('dev-login');
    expect(within(sheet).getByRole('button', { name: 'Bind' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    fireEvent.change(credentialBox(sheet), { target: { value: 'cr-ci-token' } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Bind' }));
    await flush();
    expect(asked(twin, 'bind')).toMatchObject([
      {
        plugin: 'atlas',
        connection: 'review',
        slot: 'deploy',
        credential: 'cr-ci-token',
        apply: 'next-start',
      },
    ]);
    expect(told(notices)).toEqual(['success Bound: The connection uses it from its next start.']);
    expect(slotsTable()).toBeInTheDocument();
    expect(within(slotRow('Review apps, slot deploy')).getByText('ci-token')).toBeInTheDocument();
  });

  it('changes what a bound slot is bound to, with the bound credential chosen, and clears a slot, each through the sheet that asks first', async () => {
    const { twin, notices } = await openSlots();
    press('Show details of Production, slot api');
    fireEvent.click(within(slotDetail()).getByRole('button', { name: 'Choose\u2026' }));
    await flush();
    const change = sheetOf('Bind credential');
    expect(credentialBox(change).value).toBe('cr-ci-token');
    fireEvent.change(credentialBox(change), { target: { value: 'cr-dev-login' } });
    fireEvent.click(within(change).getByRole('button', { name: 'Bind' }));
    await flush();
    expect(asked(twin, 'bind')).toMatchObject([
      { plugin: 'atlas', connection: 'production', slot: 'api', credential: 'cr-dev-login' },
    ]);
    press('Show details of Staging, slot api');
    fireEvent.click(within(slotDetail()).getByRole('button', { name: 'Clear' }));
    await flush();
    const clear = sheetOf('Clear credential');
    expect(within(clear).getAllByText('ci-token').length).toBeGreaterThan(0);
    fireEvent.click(within(clear).getByRole('button', { name: 'Clear' }));
    await flush();
    expect(asked(twin, 'unbind')).toMatchObject([
      { plugin: 'atlas', connection: 'staging', slot: 'api', apply: 'next-start' },
    ]);
    expect(told(notices)).toContain(
      'success Cleared: The connection has none from its next start.',
    );
    expect(within(slotRow('Staging, slot api')).getByText('Not bound')).toBeInTheDocument();
  });

  it("offers Clear alone for a connection's damaged record, which has no slot, and Choose and Clear for a binding of a connection the window does not list", async () => {
    await openSlots();
    press('Show details of Sandbox');
    expect(within(slotDetail()).queryByRole('button', { name: 'Choose\u2026' })).toBeNull();
    expect(within(slotDetail()).getByRole('button', { name: 'Clear' })).toBeInTheDocument();
    press('Show details of Unlisted connection, slot api');
    expect(within(slotDetail()).getByRole('button', { name: 'Choose\u2026' })).toBeInTheDocument();
    expect(within(slotDetail()).getByRole('button', { name: 'Clear' })).toBeInTheDocument();
    expect(slotDetail()).toHaveTextContent('The credential was deleted.');
  });

  it("says why the host refused to start a connection on what is bound, in the slot's detail, as the credential's detail says it", async () => {
    const refused = FILLED_CONNECTIONS.map((entry) =>
      entry.key === 'review'
        ? connection('atlas', 'review', 'Review apps', 'failed', 'CREDENTIAL_AUDIENCE_MISMATCH')
        : entry,
    );
    await openSlots(filled(NOW), refused);
    press('Show details of Review apps, slot api');
    expect(
      within(slotDetail()).getByText(
        'Not valid for this server. Use another credential, or point the connection at the server it was issued for.',
      ),
    ).toBeInTheDocument();
    expect(within(slotRow('Review apps, slot api')).getByText('Renewing')).toBeInTheDocument();
  });

  it('gives the focus back to Choose\u2026 and to Clear when their sheet is cancelled, though a click does not focus a button on a Mac', async () => {
    await openSlots();
    press('Show details of Production, slot api');
    for (const [name, title] of [
      ['Choose\u2026', 'Bind credential'],
      ['Clear', 'Clear credential'],
    ] as const) {
      const opener = within(slotDetail()).getByRole('button', { name });
      fireEvent.click(opener);
      await flush();
      fireEvent.click(within(sheetOf(title)).getByRole('button', { name: 'Cancel' }));
      await flush();
      expect(opener).toHaveFocus();
    }
  });

  describe('a slot that another window changed while the sheet was open', () => {
    const movedOf = (sheet: HTMLElement): string | null =>
      sheet.querySelector('[data-cu-part="moved"]')?.textContent ?? null;
    /** What another window does reaches this one as the host's event: the plugin's bindings are read again after the burst. */
    const otherWindow = async (
      timers: ManualClock,
      change: () => Promise<unknown>,
    ): Promise<void> => {
      await act(async () => {
        await change();
        timers.fire(COALESCE_MS);
      });
      await flush();
    };

    const open = async (
      slot: string,
      control: string,
      title: string,
    ): Promise<{
      readonly sheet: HTMLElement;
      readonly twin: Twin;
      readonly timers: ManualClock;
    }> => {
      const { twin, clock: timers } = await openSlots();
      press(`Show details of ${slot}`);
      fireEvent.click(within(slotDetail()).getByRole('button', { name: control }));
      await flush();
      return { sheet: sheetOf(title), twin, timers };
    };

    it("is said to have changed and is not changed over, for a Change from the slot's detail: the sheet opened on ci-token is refused once another window bound the slot to deploy token, nothing is asked of the host, and the list follows", async () => {
      const { sheet, twin, timers } = await open(
        'Production, slot api',
        'Choose\u2026',
        'Bind credential',
      );
      fireEvent.change(credentialBox(sheet), { target: { value: 'cr-dev-login' } });
      expect(movedOf(sheet)).toBeNull();
      expect(within(sheet).getByRole('button', { name: 'Bind' })).not.toHaveAttribute(
        'aria-disabled',
        'true',
      );
      await otherWindow(timers, async () =>
        twin.client.bind('atlas', 'production', 'api', 'cr-active', 'next-start'),
      );
      expect(movedOf(sheet)).toBe('Changed meanwhile. Now: deploy token.');
      const change = within(sheet).getByRole('button', { name: 'Bind' });
      expect(change).toHaveAttribute('aria-disabled', 'true');
      expect(change).toHaveAccessibleDescription('The slot changed meanwhile.');
      fireEvent.click(change);
      await flush();
      // The one call of a bind is the other window's.
      expect(asked(twin, 'bind')).toMatchObject([{ credential: 'cr-active' }]);
      expect(asked(twin, 'bind')).toHaveLength(1);
      fireEvent.click(within(sheet).getByRole('button', { name: 'Cancel' }));
      expect(within(slotRow('Production, slot api')).getByText('deploy token')).toBeInTheDocument();
    });

    it('is said to have changed for a slot that was bound to nothing when the sheet opened: another window bound it, and the choice is not made over it', async () => {
      const { sheet, twin, timers } = await open(
        'Review apps, slot deploy',
        'Choose\u2026',
        'Bind credential',
      );
      fireEvent.change(credentialBox(sheet), { target: { value: 'cr-ci-token' } });
      expect(movedOf(sheet)).toBeNull();
      await otherWindow(timers, async () =>
        twin.client.bind('atlas', 'review', 'deploy', 'cr-active', 'next-start'),
      );
      expect(movedOf(sheet)).toBe('Changed meanwhile. Now: deploy token.');
      const bind = within(sheet).getByRole('button', { name: 'Bind' });
      expect(bind).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(bind);
      await flush();
      expect(asked(twin, 'bind')).toHaveLength(1);
      expect(asked(twin, 'bind')).toMatchObject([
        { connection: 'review', slot: 'deploy', credential: 'cr-active' },
      ]);
    });

    it("is refused with nothing is bound now when the other window cleared the slot, for a Clear from the slot's detail", async () => {
      const { sheet, twin, timers } = await open('Staging, slot api', 'Clear', 'Clear credential');
      expect(movedOf(sheet)).toBeNull();
      await otherWindow(timers, async () =>
        twin.client.unbind('atlas', 'staging', 'api', 'next-start'),
      );
      expect(movedOf(sheet)).toBe('Changed meanwhile. Nothing is bound now.');
      const clear = within(sheet).getByRole('button', { name: 'Clear' });
      expect(clear).toHaveAttribute('aria-disabled', 'true');
      fireEvent.click(clear);
      await flush();
      expect(asked(twin, 'unbind')).toHaveLength(1);
    });

    it('is caught as the person confirms when this window has not heard of the change yet: the host is asked what the slot holds, nothing is changed, and the sheet stays open and says what it holds', async () => {
      const { sheet, twin } = await open('Staging, slot api', 'Clear', 'Clear credential');
      // The host's world changed and this window was told nothing: no event, no read.
      twin.set({
        bindings: {
          ...twin.world().bindings,
          atlas: [
            ...(twin.world().bindings.atlas ?? []).filter(
              (entry) => !(entry.connection === 'staging' && entry.slot === 'api'),
            ),
            {
              connection: 'staging',
              slot: 'api',
              credential: 'cr-dev-login',
              exists: true,
              status: 'ready',
              damaged: false,
            },
          ],
        },
      });
      expect(movedOf(sheet)).toBeNull();
      fireEvent.click(within(sheet).getByRole('button', { name: 'Clear' }));
      await flush();
      expect(movedOf(sheet)).toBe('Changed meanwhile. Now: dev-login.');
      expect(screen.getByRole('dialog', { name: 'Clear credential' })).toBe(sheet);
      expect(asked(twin, 'unbind')).toEqual([]);
      expect(panelOf()).toBeNull();
    });
  });
});

describe('making an issued credential, and asking an issuer again', () => {
  const issuedSheet = (): HTMLElement =>
    screen.getByRole('dialog', { name: 'New issued credential' });
  const asked = (twin: Twin, name: 'createIssued' | 'resetRecipe' | 'candidates') =>
    twin.calls.filter((call) => call.name === name);
  const boxOf = (sheet: HTMLElement, name: RegExp): HTMLSelectElement =>
    within(sheet).getByRole<HTMLSelectElement>('combobox', { name });
  const fieldOf = (sheet: HTMLElement, name: RegExp): HTMLElement =>
    within(sheet).getByRole('textbox', { name });
  const choose = (sheet: HTMLElement, name: RegExp, option: RegExp | string): void => {
    const box = boxOf(sheet, name);
    fireEvent.change(box, {
      target: { value: within(box).getByRole<HTMLOptionElement>('option', { name: option }).value },
    });
  };

  const openIssued = async (): Promise<HTMLElement> => {
    press('New issued credential');
    await flush();
    return issuedSheet();
  };

  const candidates = (sheet: HTMLElement): HTMLElement =>
    within(sheet).getByRole('list', { name: 'Candidates' });

  /** The sheet filled in as a person would for the issuer that makes a bearer token from a login. */
  const fill = async (sheet: HTMLElement): Promise<void> => {
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    fireEvent.click(within(candidates(sheet)).getByRole('button', { name: /Deploy robot/ }));
    fireEvent.change(fieldOf(sheet, /^audience/), { target: { value: 'https://deploy.example' } });
    choose(sheet, /^login/, /^vault login/);
    fireEvent.change(fieldOf(sheet, /^Name/), { target: { value: 'ci robot' } });
    choose(sheet, /^Longest lease/, '15 minutes');
  };

  it('is a command of the header, opens a sheet that lists the issuers of the plugins that run, and lists the ones the host does not serve with why, without letting them be chosen', async () => {
    await drawn();
    const sheet = await openIssued();
    const issuer = boxOf(sheet, /^Issuer/);
    const options = within(issuer)
      .getAllByRole<HTMLOptionElement>('option')
      .filter((option) => option.value !== '');
    expect(options.map((option) => option.textContent)).toEqual([
      'Delta Vault \u00b7 tokens \u00b7 Bearer token',
      'Delta Vault \u00b7 certs \u00b7 X.509 certificate',
      'Delta Vault \u00b7 sso \u00b7 Bearer token (may ask you to sign in)',
      "Delta Vault \u00b7 burst \u00b7 Bearer token (revokes what it makes, in a way Omniview can't use yet)",
    ]);
    expect(options.map((option) => option.disabled)).toEqual([false, false, true, true]);
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAccessibleDescription(
      'Choose an issuer.',
    );
  });

  it('shows a required setting that has choices and no placeholder as not chosen, so that the choice a person sees first is one that was chosen', async () => {
    const regional: WireIssuer = {
      plugin: 'delta-vault',
      issuer: 'tokens',
      produces: 'core.bearer/v1',
      serving: true,
      reason: '',
      parameters: [
        { name: 'region', required: true, format: '', choices: [{ value: 'eu', label: 'Europe' }] },
      ],
      inputs: [],
    };
    await drawn({ ...filled(NOW), issuers: [regional] });
    const sheet = await openIssued();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    const region = boxOf(sheet, /^region/);
    expect(region.value).toBe('');
    expect(region.options[0]).toHaveTextContent('Choose a value');
    fireEvent.change(region, { target: { value: 'eu' } });
    expect(region.value).toBe('eu');
  });

  it('asks a plugin again that could not say what it declares as the sheet opens, so that the plugin is offered for an issuer that makes what its slot takes', async () => {
    const { twin } = await drawn(filled(NOW), FILLED_CONNECTIONS, undefined, true, (own) => {
      own.fail('declarations', 'atlas', new Error('not loaded'));
    });
    const declarations = (): number =>
      twin.calls.filter((call) => call.name === 'declarations' && call.plugin === 'atlas').length;
    expect(declarations()).toBe(1);
    twin.fail('declarations', 'atlas', undefined);
    const sheet = await openIssued();
    expect(declarations()).toBe(2);
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    const plugins = within(boxOf(sheet, /^For plugin/))
      .getAllByRole<HTMLOptionElement>('option')
      .filter((option) => option.value !== '');
    expect(plugins.map((option) => [option.textContent, option.disabled])).toEqual([
      ['Atlas Deploy', false],
      ['Borealis Registry', true],
      ['Delta Vault', true],
    ]);
  });

  it('asks the issuer for its candidates when it is chosen and lists them in the order a person reads them, with where each comes from, its tier and what it claims, and offers only the plugins that have a slot that takes what the issuer makes', async () => {
    const { twin } = await drawn();
    const sheet = await openIssued();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    expect(asked(twin, 'candidates')).toMatchObject([{ plugin: 'delta-vault', issuer: 'tokens' }]);
    const rows = within(candidates(sheet))
      .getAllByRole('listitem')
      .map((item) => item.textContent);
    expect(rows).toEqual([
      'Read-only auditorVault role auditor \u00b7 level 1 of vault \u00b7 audience: https://audit.example \u00b7 region: eu',
      'Deploy robotVault role deploy-robot \u00b7 level 3 of vault \u00b7 audience: https://deploy.example',
      'Ad hoc tokenTyped by an operator',
    ]);
    const plugins = within(boxOf(sheet, /^For plugin/))
      .getAllByRole<HTMLOptionElement>('option')
      .filter((option) => option.value !== '');
    expect(plugins.map((option) => [option.textContent, option.disabled])).toEqual([
      ['Atlas Deploy', false],
      ['Borealis Registry', true],
      ['Delta Vault', true],
    ]);
    expect(boxOf(sheet, /^For plugin/).value).toBe('atlas');
  });

  it('makes the recipe once with exactly what was chosen and typed, says in a short confirmation that nothing is issued yet, and shows the new credential, which is a press away from Bind', async () => {
    const { twin, notices } = await drawn();
    const sheet = await openIssued();
    await fill(sheet);
    expect(within(sheet).getByRole('button', { name: 'Create' })).not.toHaveAttribute(
      'aria-disabled',
      'true',
    );
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(asked(twin, 'createIssued')).toMatchObject([
      {
        plugin: 'atlas',
        issuer: 'tokens',
        candidate: 'renewable',
        label: 'ci robot',
        seconds: 900,
        parameters: { audience: 'https://deploy.example' },
        inputs: { login: 'cr-vault-login' },
      },
    ]);
    expect(Object.keys(asked(twin, 'createIssued')[0]?.parameters ?? {})).toEqual(['audience']);
    expect(screen.queryByRole('dialog', { name: 'New issued credential' })).toBeNull();
    expect(told(notices)).toEqual([
      "success Created: Nothing is issued yet. The issuer is asked at a connection's start.",
    ]);
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'ci robot' }),
    ).toBeInTheDocument();
    expect(within(detailOf()).getByRole('button', { name: 'Bind' })).toBeInTheDocument();
    expect(labels()).toContain('ci robot');
  });

  it('says what is missing in short lines before it sends anything, and sends nothing', async () => {
    const { twin } = await drawn();
    const sheet = await openIssued();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    fireEvent.click(within(candidates(sheet)).getByRole('button', { name: /Deploy robot/ }));
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    expect(within(sheet).getByText('Required. Name it.')).toBeInTheDocument();
    expect(within(sheet).getAllByText('Required. Enter a value.')).toHaveLength(1);
    expect(within(sheet).getByText('Required. Choose a credential.')).toBeInTheDocument();
    expect(asked(twin, 'createIssued')).toEqual([]);
  });

  it('refuses a setting the host would refuse, by its name and before anything is sent: a no-break space, an em space, an ideographic space and a private-use character are no more printable here than for the host', async () => {
    const { twin } = await drawn();
    const sheet = await openIssued();
    await fill(sheet);
    for (const text of ['\u00a0', '\u2003', '\u3000', '\ue000']) {
      fireEvent.change(fieldOf(sheet, /^audience/), {
        target: { value: `https://deploy.example/a${text}b` },
      });
      fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
      await flush();
      expect(
        within(sheet).getByText('Not valid. Use plain text and ordinary spaces.'),
      ).toBeInTheDocument();
      expect(asked(twin, 'createIssued')).toEqual([]);
    }

    fireEvent.change(fieldOf(sheet, /^audience/), {
      target: { value: 'https://deploy.example/a b' },
    });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(asked(twin, 'createIssued')).toMatchObject([
      { parameters: { audience: 'https://deploy.example/a b' } },
    ]);
  });

  it('sends a setting exactly as it was typed, spaces and all, since the host does not trim, and trims only the name, as the entry form does', async () => {
    const { twin } = await drawn();
    const sheet = await openIssued();
    await fill(sheet);
    fireEvent.change(fieldOf(sheet, /^audience/), {
      target: { value: ' https://deploy.example ' },
    });
    fireEvent.change(fieldOf(sheet, /^scope/), { target: { value: '  ' } });
    fireEvent.change(fieldOf(sheet, /^Name/), { target: { value: '  ci robot  ' } });
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(asked(twin, 'createIssued')).toMatchObject([
      { label: 'ci robot', parameters: { audience: ' https://deploy.example ', scope: '  ' } },
    ]);
  });

  it("draws the issuer's own settings and the credentials it reads from what it declares, and drops what was typed for one issuer when another is chosen", async () => {
    await drawn();
    const sheet = await openIssued();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    expect(fieldOf(sheet, /^audience/)).toBeInTheDocument();
    expect(fieldOf(sheet, /^scope/)).toBeInTheDocument();
    expect(
      within(boxOf(sheet, /^login/))
        .getAllByRole<HTMLOptionElement>('option')
        .filter((option) => option.value !== '')
        .map((option) => option.textContent),
    ).toEqual(['vault login \u00b7 Needs attention']);
    fireEvent.change(fieldOf(sheet, /^audience/), { target: { value: 'typed for tokens' } });
    choose(sheet, /^Issuer/, /\u00b7 certs \u00b7/);
    await flush();
    expect(within(sheet).queryByRole('textbox', { name: /^audience/ })).toBeNull();
    expect(within(sheet).queryByRole('combobox', { name: /^login/ })).toBeNull();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    expect(fieldOf(sheet, /^audience/)).toHaveValue('');
  });

  it("says a failure of the issuer in the host's own words, offers to ask again, and asks the issuer again when the person does", async () => {
    const { twin } = await drawn();
    twin.fail(
      'candidates',
      'delta-vault',
      refusal(
        'omniview:credential/issuer',
        'CREDENTIAL_ISSUER_FAILED',
        502,
        'The issuer did not answer. Try again.',
      ),
    );
    const sheet = await openIssued();
    choose(sheet, /^Issuer/, /\u00b7 tokens \u00b7/);
    await flush();
    expect(within(sheet).getByText('The issuer did not answer. Try again.')).toBeInTheDocument();
    expect(within(sheet).queryByRole('list', { name: 'Candidates' })).toBeNull();
    expect(within(sheet).getByRole('button', { name: 'Create' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    twin.fail('candidates', 'delta-vault', undefined);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Try again' }));
    await flush();
    expect(asked(twin, 'candidates')).toHaveLength(2);
    expect(candidates(sheet)).toBeInTheDocument();
    expect(within(sheet).queryByText('The issuer did not answer. Try again.')).toBeNull();
  });

  it("says the host's refusal in the sheet, which stays open with what was typed", async () => {
    const { twin } = await drawn();
    twin.fail(
      'createIssued',
      'atlas',
      refusal(
        'omniview:validation',
        'CREDENTIAL_ISSUER_PARAMETER_INVALID',
        422,
        'The value of "audience" must be 1 to 2048 bytes of printable text on one line. Enter another value.',
      ),
    );
    const sheet = await openIssued();
    await fill(sheet);
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(issuedSheet()).toBe(sheet);
    expect(
      within(sheet).getByText(
        'The value of "audience" must be 1 to 2048 bytes of printable text on one line. Enter another value.',
      ),
    ).toBeInTheDocument();
    expect(fieldOf(sheet, /^audience/)).toHaveValue('https://deploy.example');
    expect(fieldOf(sheet, /^Name/)).toHaveValue('ci robot');
    expect(panelOf()).toBeNull();
  });

  it('asks for the seconds of a longest lease the person types, which is 0 or from 2 to 86,400, and sends them', async () => {
    const { twin } = await drawn();
    const sheet = await openIssued();
    await fill(sheet);
    choose(sheet, /^Longest lease/, 'Other\u2026');
    fireEvent.change(fieldOf(sheet, /^Seconds/), { target: { value: '1' } });
    expect(within(sheet).getByText('Not valid. Use 0, or 2 to 86,400.')).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    expect(asked(twin, 'createIssued')).toEqual([]);
    fireEvent.change(fieldOf(sheet, /^Seconds/), { target: { value: '120' } });
    expect(within(sheet).queryByText('Not valid. Use 0, or 2 to 86,400.')).toBeNull();
    fireEvent.click(within(sheet).getByRole('button', { name: 'Create' }));
    await flush();
    expect(asked(twin, 'createIssued')).toMatchObject([{ seconds: 120 }]);
  });

  it('offers Ask again for an issued credential the host stopped asking the issuer for, and for no other, and says what the host answered', async () => {
    const { twin, notices } = await drawn(
      withLease(filled(NOW), 'atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', { failure: 'refused' }),
    );
    for (const name of ['deploy token', 'nightly job', 'ci-token']) {
      press(`Show details of ${name}`);
      expect(within(detailOf()).queryByRole('button', { name: 'Ask again' })).toBeNull();
    }

    press('Show details of release token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Ask again' }));
    await flush();
    expect(asked(twin, 'resetRecipe')).toMatchObject([
      { plugin: 'atlas', id: 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA' },
    ]);
    expect(told(notices)).toEqual(['info Asking again: The issuer is asked for a lease again.']);
    expect(
      within(detailOf()).getByRole('heading', { level: 2, name: 'release token' }),
    ).toBeInTheDocument();
  });

  it("says the host's refusal of Ask again in the detail, under the actions where it was pressed, and in a toast as well, until the person asks again", async () => {
    const { twin, notices } = await drawn(
      withLease(filled(NOW), 'atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', { failure: 'refused' }),
    );
    twin.fail(
      'resetRecipe',
      'atlas',
      refusal(
        'omniview:resource/not-found',
        'CREDENTIAL_NOT_FOUND',
        404,
        'The credential was not found.',
      ),
    );
    const said = () => detailOf().querySelector<HTMLElement>('[data-cu-part="ask-refused"]');
    press('Show details of release token');
    expect(said()).toBeNull();
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Ask again' }));
    await flush();
    expect(said()?.textContent).toContain("Couldn't ask again");
    expect(said()?.textContent).toContain('The credential was not found.');
    expect(
      said()?.compareDocumentPosition(within(detailOf()).getByText('Plugin', { selector: 'dt' })) ??
        0,
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(told(notices)).toEqual(["error Couldn't ask again: The credential was not found."]);
    // Asked again, and the host answers: the line of the refusal is put away.
    twin.fail('resetRecipe', 'atlas', undefined);
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Ask again' }));
    await flush();
    expect(said()).toBeNull();
    expect(told(notices)).toContain('info Asking again: The issuer is asked for a lease again.');
  });

  it('puts the line of a refused Ask again away when the lease moved, which made it stale, and says it for no other credential', async () => {
    const { twin, clock: timers } = await drawn(
      withLease(filled(NOW), 'atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', { failure: 'refused' }),
    );
    twin.fail(
      'resetRecipe',
      'atlas',
      refusal(
        'omniview:resource/not-found',
        'CREDENTIAL_NOT_FOUND',
        404,
        'The credential was not found.',
      ),
    );
    const said = () => detailOf().querySelector<HTMLElement>('[data-cu-part="ask-refused"]');
    press('Show details of release token');
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'Ask again' }));
    await flush();
    expect(said()).not.toBeNull();
    press('Show details of deploy token');
    expect(said()).toBeNull();
    press('Show details of release token');
    expect(said()).not.toBeNull();
    twin.set(
      withLease(twin.world(), 'atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA', { failure: 'rejected' }),
    );
    await act(async () => {
      twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA' });
      timers.fire(COALESCE_MS);
    });
    await flush();
    expect(said()).toBeNull();
  });

  it('offers no Ask again where the credential an input reads was deleted, which asking cannot help, and offers a new issued credential instead, which opens the sheet that makes one', async () => {
    const { twin } = await drawn();
    press('Show details of release token');
    expect(within(detailOf()).queryByRole('button', { name: 'Ask again' })).toBeNull();
    fireEvent.click(within(detailOf()).getByRole('button', { name: 'New issued credential' }));
    await flush();
    expect(issuedSheet()).toBeInTheDocument();
    expect(asked(twin, 'resetRecipe')).toEqual([]);
  });

  it('gives the focus back to New issued credential in the detail of a recipe whose input was deleted when its sheet is cancelled, though a click does not focus a button on a Mac', async () => {
    await drawn();
    press('Show details of release token');
    const opener = within(detailOf()).getByRole('button', { name: 'New issued credential' });
    fireEvent.click(opener);
    await flush();
    fireEvent.click(within(issuedSheet()).getByRole('button', { name: 'Cancel' }));
    await flush();
    expect(opener).toHaveFocus();
  });
});

describe('the leases of the issuers that revoke', () => {
  const MINUTE = 60_000;
  const at = (minutes: number): number => NOW + minutes * MINUTE;
  const squash = (element: Element | null | undefined): string =>
    (element?.textContent ?? '').replace(/\s+/g, ' ').trim();
  const cardOf = (): HTMLElement | null =>
    detailOf().querySelector<HTMLElement>('[data-cu-part="revocation"]');
  const blocksOf = (card: HTMLElement): HTMLElement[] => [
    ...card.querySelectorAll<HTMLElement>('[data-cu-part="lease-line"]'),
  ];
  const noticeOf = (): HTMLElement | null =>
    document.querySelector<HTMLElement>('[data-cu-part="revocation-notice"]');
  const sheetOf = (): HTMLElement => screen.getByRole('dialog', { name: 'Not revoked yet' });
  const show = (name: string): void => {
    press(`Show details of ${name}`);
  };

  describe('in the detail of an issued credential', () => {
    it('draw, under its lease, the leases it made, newest first: the latest four in full, and the rest by their words', async () => {
      await drawn(revoking(NOW));
      show('deploy token');
      expect(
        within(detailOf()).getByRole('heading', { level: 3, name: 'Revocation' }),
      ).toBeInTheDocument();
      const blocks = blocksOf(cardOf()!);
      expect(blocks.map((block) => block.dataset.cuLease)).toEqual([
        'serving',
        'owed',
        'revoked',
        'revoked',
      ]);
      expect(squash(cardOf()!.querySelector('[data-cu-part="revocation-earlier"]'))).toBe(
        'Earlier: 2 revoked, 1 ended by itself.',
      );
      expect(squash(blocks[0])).toContain('In use');
      expect(squash(blocks[0])).toContain(localOf(at(47)));
      expect(squash(blocks[2])).toContain('Revoked');
      expect(squash(blocks[2])).not.toContain('Valid until');
    });

    it('say of a revocation that is owed when the host stopped using the lease and why, when the issuer is asked next, until when the lease can be valid, how often it was asked, and why it is not done', async () => {
      await drawn(revoking(NOW));
      show('deploy token');
      const owed = blocksOf(cardOf()!)[1];
      const text = squash(owed);
      expect(owed.querySelector('[data-ov-icon-motion]')).toBeNull();
      expect(text).toContain('Revocation pending');
      expect(within(owed).getByText('Ended').nextElementSibling).toHaveTextContent(
        `6m ago ${localOf(at(-6))}A newer one took over.`,
      );
      expect(within(owed).getByText('Next try').nextElementSibling).toHaveTextContent(
        `in 2m ${localOf(at(2))}`,
      );
      expect(within(owed).getByText('Valid until').nextElementSibling).toHaveTextContent(
        `in 54m ${localOf(at(54))}`,
      );
      expect(within(owed).getByText('Tries').nextElementSibling).toHaveTextContent('3 tries');
      expect(within(owed).getByText('Why').nextElementSibling).toHaveTextContent(
        "The issuer can't be reached. Omniview tries again.",
      );
    });

    it('say of a revocation that is not known where the lease stays valid until, and never draw it as settled', async () => {
      await drawn(revoking(NOW));
      show('build token');
      const [unknown] = blocksOf(cardOf()!);
      expect(unknown?.dataset.cuLease).toBe('unknown');
      expect(squash(unknown)).toContain('Revocation unknown');
      expect(within(unknown).getByText('Valid until').nextElementSibling).toHaveTextContent(
        `in 1h ${localOf(at(95))}`,
      );
      expect(squash(unknown)).toContain("The issuer can't end this kind of lease.");
      expect(squash(unknown)).not.toContain('Revoked');
      expect(unknown?.querySelector('[data-ov-role="healthy"]')).toBeNull();
      expect(unknown?.querySelector('[data-ov-role="info"]')).not.toBeNull();
    });

    it('say of a revocation the host gave up on why, until when the lease can be valid, and, where it cannot read what it kept, that the lease is unreadable', async () => {
      await drawn(revoking(NOW));
      show('nightly job');
      const [failed] = blocksOf(cardOf()!);
      expect(squash(failed)).toContain('Revocation failed');
      expect(squash(failed)).toContain('The issuer refused to revoke it.');
      expect(squash(failed)).toContain(localOf(at(30)));
      expect(squash(failed)).toContain('You deleted the credential.');
      show('release token');
      const [unreadable] = blocksOf(cardOf()!);
      expect(squash(unreadable)).toContain('Unreadable');
      expect(squash(unreadable)).not.toContain('Revocation failed');
      expect(squash(unreadable)).toContain(
        "This version of Omniview can't read what it kept to revoke it by, so it can't try.",
      );
    });

    it('say of a lease that ended by itself that there was nothing to revoke', async () => {
      await drawn(revoking(NOW));
      show('audit token');
      const [ended] = blocksOf(cardOf()!);
      expect(squash(ended)).toContain('Ended by itself');
      expect(squash(ended)).toContain('It reached its expiry.');
      expect(squash(ended)).not.toContain('Valid until');
    });

    it("are not drawn for a credential that was entered, nor for an issued one that has made none, where the host's journal was read", async () => {
      await drawn(revoking(NOW));
      show('ci-token');
      expect(cardOf()).toBeNull();
      show('preview token');
      expect(cardOf()).toBeNull();
      expect(detailOf().querySelector('[data-cu-part="revocation-unread"]')).toBeNull();
    });

    it("say that the host's journal could not be read where it could not, and draw nothing that would say there is nothing to revoke", async () => {
      await drawn(
        revoking(NOW),
        FILLED_CONNECTIONS,
        (page) => page,
        true,
        (twin) => {
          twin.fail('revocations', undefined, new Error('the host failed'));
        },
      );
      show('deploy token');
      expect(cardOf()).toBeNull();
      expect(detailOf().querySelector('[data-cu-part="revocation-unread"]')).toHaveTextContent(
        "Revocations couldn't be read, so this may be out of date.",
      );
      expect(noticeOf()).toBeNull();
    });

    it('say a state and a reason of a newer host as unknown, and name no reason it cannot', async () => {
      const world = {
        ...revoking(NOW),
        revocations: [
          revocation({
            id: 'op-new',
            credentialID: 'cr-active',
            label: 'deploy token',
            state: 'paused',
            reason: 'sulking',
            ended: new Date(at(-1)).toISOString(),
          }),
        ],
      };
      await drawn(world);
      show('deploy token');
      const [odd] = blocksOf(cardOf()!);
      expect(squash(odd)).toContain('Unknown');
      expect(squash(odd)).not.toContain('Revoked');
    });

    it('follow the host: an entry that moved is read again, and the card says what it stands at now', async () => {
      const { twin, clock } = await drawn(revoking(NOW));
      show('deploy token');
      expect(blocksOf(cardOf()!)[1]?.dataset.cuLease).toBe('owed');
      twin.set({
        revocations: (twin.world().revocations ?? []).map((entry) =>
          entry.id === 'op-active-6'
            ? { ...entry, state: 'revoked', reason: '', settled: new Date(at(1)).toISOString() }
            : entry,
        ),
      });
      await act(async () => {
        twin.emit({ kind: 'revocation', id: 'op-active-6' });
        clock.fire(COALESCE_MS);
      });
      await flush();
      expect(blocksOf(cardOf()!)[1]?.dataset.cuLease).toBe('revoked');
    });
  });

  describe('the notice over the list', () => {
    it('says how many leases are not revoked yet and how they stand, as a warning where the host gave up on one', async () => {
      await drawn(revoking(NOW));
      // The title is a sentence of its own: the notice draws the line after it on the same row.
      expect(noticeOf()).toHaveTextContent(
        '4 leases are not revoked yet. 2 waiting, 2 could not be revoked.',
      );
      expect(within(noticeOf()!).getByRole('button', { name: 'Show' })).toBeInTheDocument();
      expect(noticeOf()!.querySelector('[data-ov-tone="warning"]')).not.toBeNull();
      expect(document.querySelector('[data-cu-part="list"]')).toHaveAttribute('data-cu-notice');
    });

    it('is an information where leases only wait, and is not drawn where none is waiting or given up on', async () => {
      await drawn({
        ...revoking(NOW),
        revocations: [
          revocation({
            id: 'op-1',
            credentialID: 'cr-active',
            label: 'deploy token',
            state: 'owed',
            reason: 'unreachable',
          }),
          revocation({ id: 'op-2', credentialID: 'cr-active', label: 'deploy token' }),
        ],
      });
      expect(noticeOf()).toHaveTextContent('1 lease is not revoked yet');
      expect(noticeOf()!.querySelector('[data-ov-tone="info"]')).not.toBeNull();
      cleanup();
      await drawn({
        ...revoking(NOW),
        revocations: [
          revocation({ id: 'op-2', credentialID: 'cr-active', label: 'deploy token' }),
          revocation({
            id: 'op-3',
            credentialID: 'cr-renewing',
            label: 'build token',
            state: 'unknown',
            reason: 'issuer-cannot',
          }),
        ],
      });
      expect(noticeOf()).toBeNull();
      expect(document.querySelector('[data-cu-part="list"]')).not.toHaveAttribute('data-cu-notice');
      cleanup();
      await drawn();
      expect(noticeOf()).toBeNull();
    });

    it('lists the leases that are not revoked yet in a sheet, each under the credential it was made for, by the label the host kept where that credential was deleted, and closes', async () => {
      await drawn(revoking(NOW));
      fireEvent.click(within(noticeOf()!).getByRole('button', { name: 'Show' }));
      await flush();
      const sheet = sheetOf();
      const blocks = [...sheet.querySelectorAll<HTMLElement>('[data-cu-part="lease-line"]')];
      expect(
        blocks.map((block) => squash(within(block).getByText('Credential').nextElementSibling)),
      ).toEqual([
        'deploy token',
        'nightly job',
        'release token',
        'old robot \u00b7 Deleted credential',
      ]);
      expect(blocks.map((block) => block.dataset.cuLease)).toEqual([
        'owed',
        'failed',
        'failed',
        'owed',
      ]);
      const gone = blocks[3];
      expect(squash(gone)).toContain('Revocation pending');
      expect(squash(gone)).toContain(
        "The issuer's plugin isn't running. Omniview asks as soon as it starts.",
      );
      expect(squash(blocks[2])).toContain('Unreadable');
      fireEvent.click(within(sheet).getAllByRole('button', { name: 'Close' }).at(-1)!);
      await flush();
      expect(screen.queryByRole('dialog', { name: 'Not revoked yet' })).toBeNull();
    });

    it('goes when the last lease is revoked, and the sheet that is open says that nothing is waiting', async () => {
      const { twin, clock } = await drawn(revoking(NOW));
      fireEvent.click(within(noticeOf()!).getByRole('button', { name: 'Show' }));
      await flush();
      expect(sheetOf().querySelectorAll('[data-cu-part="lease-line"]')).toHaveLength(4);
      twin.set({
        revocations: (twin.world().revocations ?? []).map((entry) => ({
          ...entry,
          state: 'revoked',
          reason: '',
        })),
      });
      await act(async () => {
        twin.emit({ kind: 'revocation', id: 'op-gone-1' });
        clock.fire(COALESCE_MS);
      });
      await flush();
      expect(noticeOf()).toBeNull();
      expect(sheetOf()).toHaveTextContent('Nothing is waiting to be revoked now.');
      expect(sheetOf().querySelectorAll('[data-cu-part="lease-line"]')).toHaveLength(0);
    });

    it('is not drawn over a panel: a store that cannot be used has no list, and its journal is not asked', async () => {
      const { twin } = await drawn({
        ...revoking(NOW),
        status: unusable('custody-locked', 'retry'),
      });
      expect(noticeOf()).toBeNull();
      expect(twin.calls.some((call) => call.name === 'revocations')).toBe(false);
    });
  });

  describe('in the dialog that deletes a credential', () => {
    const dialog = (): HTMLElement => screen.getByRole('dialog', { name: 'Delete credential' });
    const ask = (name: string): void => {
      show(name);
      fireEvent.click(within(detailOf()).getByRole('button', { name: 'Delete' }));
    };

    const said = (): string =>
      squash(dialog().querySelector('[data-cu-part="delete-revocations"]'));

    it('says of a credential that issuers sign in with that the host first ends the leases in use and the ones that are owed and asks the issuers to revoke them, what cannot be revoked once it is gone and until when each lease stays valid', async () => {
      await drawn(revoking(NOW));
      ask('vault login');
      expect(said()).toContain(
        `Before it is deleted, Omniview ends 2 leases that are in use or waiting to be revoked and asks the issuers to revoke them, for up to 10 seconds. What is not revoked by then can't be once it is gone. They stay valid until ${localOf(at(54))} at the latest.`,
      );
      expect(said()).toContain(
        `1 lease can't be revoked: this kind of lease ends at its expiry. It stays valid until ${localOf(at(95))} at the latest.`,
      );
      expect(said()).not.toContain('could not be revoked');
    });

    it('says of an issued credential that the host asks the issuer to revoke the lease it holds, and keeps asking for what is owed, and no longer says that a lease already given is not revoked', async () => {
      await drawn(revoking(NOW));
      ask('deploy token');
      expect(said()).toContain(
        'Omniview asks the issuer to revoke the lease it holds, once the credential is deleted.',
      );
      expect(said()).toContain(
        '1 lease is still waiting to be revoked. Omniview keeps asking after the credential is gone.',
      );
      expect(dialog()).toHaveTextContent('The host drops the lease it holds of it.');
      expect(dialog()).not.toHaveTextContent('is not revoked at the service');
    });

    it('keeps its old words where the host holds no lease of the credential, and says nothing of leases where none concerns it', async () => {
      await drawn(revoking(NOW));
      ask('archive token');
      expect(dialog()).toHaveTextContent('A lease already given is not revoked at the service.');
      expect(dialog().querySelector('[data-cu-part="delete-revocations"]')).toBeNull();
      fireEvent.click(within(dialog()).getByRole('button', { name: 'Cancel' }));
      ask('dev-login');
      expect(dialog().querySelector('[data-cu-part="delete-revocations"]')).toBeNull();
    });

    it('says nothing of leases where the journal was never read, and the old words stand', async () => {
      await drawn(filled(NOW));
      ask('deploy token');
      expect(dialog().querySelector('[data-cu-part="delete-revocations"]')).toBeNull();
      expect(dialog()).toHaveTextContent('A lease already given is not revoked at the service.');
    });
  });

  describe('in the dialog that resets the store', () => {
    it('says, where the store went bad after the journal was read, that the host may not be able to revoke the leases before it is erased, and until when the last of them may stay valid', async () => {
      const { twin } = await drawn(revoking(NOW));
      const bad = unusable('damaged', 'user');
      twin.set({ status: bad });
      await act(async () => {
        twin.emit({ kind: 'status', status: bad });
      });
      await flush();
      press('Reset store');
      expect(squash(dialogOf().querySelector('[data-cu-part="reset-revocations"]'))).toBe(
        `The store can't be read, so Omniview may not be able to revoke 6 leases before it is erased. They may stay valid until ${localOf(at(120))} at the latest.`,
      );
    });

    it('says nothing of leases where the journal was never read, which is the store of a first reset', async () => {
      await drawn({ ...revoking(NOW), status: unusable('damaged', 'user') });
      press('Reset store');
      expect(dialogOf().querySelector('[data-cu-part="reset-revocations"]')).toBeNull();
    });

    it('says, where the store can be used, that the host first ends the leases in use and the ones that are owed and asks the issuers to revoke them, and what it cannot revoke once the store is erased', () => {
      const view = {
        entries: revocationsOf(revoking(NOW).revocations),
        read: true,
        failed: false,
        now: () => NOW,
      };
      render(
        <ResetDialog
          revocations={view}
          usable
          pending={false}
          onConfirm={vi.fn()}
          onCancel={vi.fn()}
        />,
      );
      const said = squash(dialogOf().querySelector('[data-cu-part="reset-revocations"]'));
      expect(said).toContain(
        `Before the store is erased, Omniview ends 3 leases that are in use or waiting to be revoked and asks the issuers to revoke them, for up to 15 seconds. What is not revoked by then can't be once the store is erased. They stay valid until ${localOf(at(120))} at the latest.`,
      );
      expect(said).toContain(
        `2 leases could not be revoked. They stay valid until ${localOf(at(30))} at the latest.`,
      );
      expect(said).toContain(
        `1 lease can't be revoked: this kind of lease ends at its expiry. It stays valid until ${localOf(at(95))} at the latest.`,
      );
    });
  });
});
