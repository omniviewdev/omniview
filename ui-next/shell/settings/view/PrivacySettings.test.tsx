import { act, screen, within } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { loadMarkdown } from '../../../testing/markdown';
import { mount, settle, teardown, type Mounted } from '../testing';
import { PrivacyActionsContext, type PrivacyActions } from './privacyActions';
import {
  effectiveLevelOf,
  LevelReaderContext,
  type EffectiveLevel,
  type LevelReader,
} from './telemetryLevel';

// The Privacy & Diagnostics page over the real session and form, with a host in memory and a level reader the test drives: the first read and the
// `telemetry/level` events the host publishes after it.

// The catalogue sheet draws Markdown.
beforeAll(loadMarkdown);
afterEach(teardown);

function fakeReader(first: EffectiveLevel | undefined) {
  const listeners = new Set<(state: EffectiveLevel) => void>();
  const reader: LevelReader = {
    read: async () => first,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  return {
    reader,
    publish: (state: EffectiveLevel) => {
      act(() => {
        for (const listener of listeners) {
          listener(state);
        }
      });
    },
    listening: () => listeners.size,
  };
}

type OpenOptions = {
  readonly values?: Record<string, unknown>;
  readonly stored?: Record<string, boolean>;
  readonly actions?: PrivacyActions;
};

/** Actions that answer nothing yet: a test that presses a button hands the page its own. */
const idleActions: PrivacyActions = {
  catalog: async () => new Promise<string>(() => undefined),
  openDiagnosticsFolder: async () => new Promise<void>(() => undefined),
  sent: async () => new Promise<string>(() => undefined),
};

async function mountWith(
  first: EffectiveLevel | undefined,
  { actions = idleActions, ...options }: OpenOptions = {},
) {
  const fake = fakeReader(first);
  const wrapper = ({ children }: PropsWithChildren) => (
    <LevelReaderContext value={fake.reader}>
      <PrivacyActionsContext value={actions}>{children}</PrivacyActionsContext>
    </LevelReaderContext>
  );
  const m = await mount({ ...options, wrapper });
  return { m, ...fake };
}

async function goTo(m: Mounted, title: string): Promise<void> {
  await m.user.click(
    screen.getByRole('treeitem', {
      name: new RegExp(`^${title.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}(, Modified)?$`),
    }),
  );
  await settle(m.clock);
}

async function openPrivacy(first: EffectiveLevel | undefined, options: OpenOptions = {}) {
  const opened = await mountWith(first, options);
  await goTo(opened.m, 'Privacy & Diagnostics');
  return opened;
}

const SETTINGS_LEVEL: EffectiveLevel = { level: 'local', locked: false, source: 'settings' };
const HEADER = 'telemetry.endpoint_header';
const SENTINEL = 'Authorization: Bearer privacy-sentinel-7c1e';

const advanced = () => screen.getByRole('button', { name: 'Export Endpoint' });
const levelNote = () => document.querySelector('[data-settings-part="level-note"]');

async function openAdvanced(m: Mounted): Promise<void> {
  if (advanced().getAttribute('aria-expanded') !== 'true') {
    await m.user.click(advanced());
  }
}

describe('the Privacy page', () => {
  it('leads with what Omniview shares and keeps the self-hosted fields folded under Export Endpoint', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    expect(screen.getByRole('region', { name: 'Privacy & Diagnostics' })).toBeInTheDocument();
    expect(document.querySelector('[data-settings-row="telemetry.level"]')).not.toBeNull();
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    expect(document.querySelector('[data-settings-row="telemetry.endpoint"]')).toBeNull();
    await openAdvanced(m);
    const rows = [
      ...document.querySelectorAll<HTMLElement>(
        '[data-settings-group="Export Endpoint"] [data-settings-row]',
      ),
    ].map((row) => row.dataset.settingsRow);
    expect(rows).toEqual([
      'telemetry.endpoint',
      'telemetry.endpoint_header',
      'telemetry.deployment_tag',
    ]);
    expect(levelNote()).toBeNull();
  });

  it('sends the level the person picks to the host, as the one setting', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    await m.user.selectOptions(
      screen.getByRole('combobox', { name: 'What Omniview shares' }),
      'Crashes and errors',
    );
    await settle(m.clock);
    expect(m.host.calls.commit).toEqual([{ 'telemetry.level': 'error' }]);
  });

  it('opens Export Endpoint by itself when an endpoint is already set up', async () => {
    await openPrivacy(
      { level: 'all', locked: false, source: 'settings' },
      { values: { 'telemetry.endpoint': 'localhost:4318', 'telemetry.level': 'all' } },
    );
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'OTLP endpoint' })).toHaveValue('localhost:4318');
  });

  it('says when the organization fixes the level, and the choice cannot be changed', async () => {
    await openPrivacy({ level: 'crash', locked: true, source: 'policy' });
    expect(levelNote()).toHaveTextContent('Set by your organization.');
    expect(levelNote()).toHaveTextContent(
      "Your organization's policy sets what Omniview shares to Crash reports.",
    );
    expect(screen.getByRole('combobox', { name: 'What Omniview shares' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  it("says when the organization only caps the level, and the choice stays the person's", async () => {
    await openPrivacy({ level: 'error', locked: false, source: 'policy' });
    expect(levelNote()).toHaveTextContent('Limited by your organization');
    expect(levelNote()).toHaveTextContent('allows no more than Crashes and errors');
    expect(screen.getByRole('combobox', { name: 'What Omniview shares' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('warns when the policy file cannot be used, and leaves the choice to the person', async () => {
    await openPrivacy({
      level: 'local',
      locked: false,
      source: 'settings',
      policyWarning: 'Omniview could not use the policy file.',
    });
    const warning = document.querySelector('[data-settings-part="policy-warning"]');
    expect(warning).toHaveTextContent('Omniview could not use the policy file.');
    expect(levelNote()).toBeNull();
    expect(screen.getByRole('combobox', { name: 'What Omniview shares' })).not.toHaveAttribute(
      'aria-disabled',
    );
  });

  it('draws no policy warning when the policy file is fine', async () => {
    await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    expect(document.querySelector('[data-settings-part="policy-warning"]')).toBeNull();
  });

  it('says when an environment variable sets the level for this session', async () => {
    await openPrivacy({ level: 'off', locked: false, source: 'env' });
    expect(levelNote()).toHaveTextContent(
      'An environment variable sets what Omniview shares to Off until Omniview restarts.',
    );
  });

  it('follows the level the host publishes after the first read, and stops listening when it is gone', async () => {
    const { m, publish, listening } = await openPrivacy({
      level: 'local',
      locked: false,
      source: 'settings',
    });
    expect(levelNote()).toBeNull();
    publish({ level: 'crash', locked: true, source: 'policy' });
    expect(levelNote()).toHaveTextContent('Set by your organization.');
    publish({ level: 'local', locked: false, source: 'settings' });
    expect(levelNote()).toBeNull();
    expect(listening()).toBe(1);
    m.unmount();
    expect(listening()).toBe(0);
  });

  it('draws no note when the host does not say what level is in effect', async () => {
    await openPrivacy(undefined);
    expect(levelNote()).toBeNull();
    expect(document.querySelector('[data-settings-row="telemetry.level"]')).not.toBeNull();
  });

  it('opens Export Endpoint for a search result in it, and puts the focus on that setting', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    await m.user.type(
      screen.getByRole('searchbox', { name: 'Search settings' }),
      'Deployment tag{Enter}',
    );
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Deployment tag' })).toHaveFocus();
  });

  it('opens Export Endpoint for a search result in it found from another page, and a later visit from the sidebar finds it folded', async () => {
    const { m } = await mountWith(SETTINGS_LEVEL);
    await goTo(m, 'Editor');
    await m.user.type(
      screen.getByRole('searchbox', { name: 'Search settings' }),
      'Deployment tag{Enter}',
    );
    await settle(m.clock);
    expect(screen.getByRole('region', { name: 'Privacy & Diagnostics' })).toBeInTheDocument();
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Deployment tag' })).toHaveFocus();
    await goTo(m, 'Editor');
    await goTo(m, 'Privacy & Diagnostics');
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    expect(document.querySelector('[data-settings-row="telemetry.deployment_tag"]')).toBeNull();
  });

  it('can fold Export Endpoint again after a search opened it', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    await m.user.type(
      screen.getByRole('searchbox', { name: 'Search settings' }),
      'Deployment tag{Enter}',
    );
    await m.user.click(advanced());
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
  });
});

describe('the buttons of the Privacy page', () => {
  const CATALOG =
    '# Omniview telemetry catalogue\n\n| Level | Uploaded |\n|---|---|\n| `local` (default) | nothing |\n';
  const collected = () => screen.getByRole('button', { name: 'What’s collected' });
  const folder = () => screen.getByRole('button', { name: 'Open diagnostics folder' });
  const catalogSheet = () => screen.queryByRole('dialog', { name: 'What’s collected' });

  /** A host call the test answers by hand. */
  function pending<T>() {
    let resolve: (value: T) => void = () => undefined;
    let reject: (reason: unknown) => void = () => undefined;
    const promise = new Promise<T>((yes, no) => {
      resolve = yes;
      reject = no;
    });
    return { promise, resolve, reject };
  }

  it('offers what is collected, what has been sent and the diagnostics folder, and none of the buttons whose host side is still to come', async () => {
    await openPrivacy(SETTINGS_LEVEL);
    const row = document.querySelector('[data-settings-part="privacy-actions"]');
    expect(row).not.toBeNull();
    expect(collected()).toBeEnabled();
    expect(folder()).toBeEnabled();
    expect(screen.getByRole('button', { name: 'What’s been sent' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: /Delete shared data/ })).toBeNull();
  });

  it('shows the catalogue the host reads, in a sheet over the page, and closes it', async () => {
    const catalog = vi.fn(async () => CATALOG);
    const { m } = await openPrivacy(SETTINGS_LEVEL, { actions: { ...idleActions, catalog } });
    expect(catalogSheet()).toBeNull();
    await m.user.click(collected());
    expect(catalog).toHaveBeenCalledTimes(1);
    expect(catalogSheet()).not.toBeNull();
    expect(
      await screen.findByRole('heading', { name: 'Omniview telemetry catalogue' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'Telemetry catalogue' })).toHaveTextContent(
      'nothing',
    );
    expect(screen.getByRole('cell', { name: 'local (default)' })).toBeInTheDocument();
    await m.user.click(
      within(screen.getByRole('dialog', { name: 'What’s collected' })).getByRole('button', {
        name: 'Close',
      }),
    );
    expect(catalogSheet()).toBeNull();
    expect(screen.getByRole('region', { name: 'Privacy & Diagnostics' })).toBeInTheDocument();
  });

  it('says when the catalogue could not be read, and reads it again on Retry', async () => {
    const catalog = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new Error('gone'))
      .mockResolvedValue(CATALOG);
    const { m } = await openPrivacy(SETTINGS_LEVEL, { actions: { ...idleActions, catalog } });
    await m.user.click(collected());
    expect(await screen.findByText('Couldn’t load the telemetry catalogue')).toBeInTheDocument();
    await m.user.click(screen.getByRole('button', { name: /Retry/ }));
    expect(
      await screen.findByRole('heading', { name: 'Omniview telemetry catalogue' }),
    ).toBeInTheDocument();
    expect(catalog).toHaveBeenCalledTimes(2);
  });

  const LEDGER = [
    JSON.stringify({
      signal: 'traces',
      time: '2026-12-17T09:30:00Z',
      body: { resourceSpans: [{ name: 'plugin.load' }] },
    }),
    'not a payload',
    JSON.stringify({ signal: 'logs', time: '2026-12-18T08:00:00Z', body: { resourceLogs: [] } }),
    JSON.stringify({
      signal: 'traces',
      time: '2026-12-18T08:05:00Z',
      body: { resourceSpans: [{ name: 'app.start' }] },
    }),
  ].join('\n');

  it('lists what has been sent by day and signal, and unfolds one payload as it was sent', async () => {
    const sent = vi.fn(async () => LEDGER);
    const { m } = await openPrivacy(SETTINGS_LEVEL, { actions: { ...idleActions, sent } });
    await m.user.click(screen.getByRole('button', { name: 'What’s been sent' }));
    const sheet = await screen.findByRole('dialog', { name: 'What’s been sent' });
    expect(sent).toHaveBeenCalledTimes(1);
    const days = within(sheet)
      .getAllByRole('heading', { level: 3 })
      .map((h) => h.textContent ?? '');
    expect(days[0]).toContain('2026-12-18');
    expect(days[1]).toContain('2026-12-17');
    await m.user.click(within(sheet).getByRole('button', { name: /traces/ }));
    await m.user.click(within(sheet).getByRole('button', { name: /08:05:00/ }));
    expect(within(sheet).getByLabelText('Payload as sent')).toHaveTextContent('app.start');
  });

  it('says when nothing has been sent, and when the ledger could not be read', async () => {
    const sent = vi
      .fn<() => Promise<string>>()
      .mockResolvedValueOnce('')
      .mockRejectedValueOnce(new Error('gone'));
    const { m } = await openPrivacy(SETTINGS_LEVEL, { actions: { ...idleActions, sent } });
    await m.user.click(screen.getByRole('button', { name: 'What’s been sent' }));
    expect(await screen.findByText('No diagnostics have been sent')).toBeInTheDocument();
    await m.user.click(
      within(screen.getByRole('dialog', { name: 'What’s been sent' })).getByRole('button', {
        name: 'Close',
      }),
    );
    await m.user.click(screen.getByRole('button', { name: 'What’s been sent' }));
    expect(await screen.findByText('Couldn’t load what has been sent')).toBeInTheDocument();
  });

  it('asks the host to show its diagnostics folder, naming no path, and waits for it', async () => {
    const answer = pending<void>();
    const openDiagnosticsFolder = vi.fn(async (...args: unknown[]) => {
      expect(args).toEqual([]);
      return answer.promise;
    });
    const { m } = await openPrivacy(SETTINGS_LEVEL, {
      actions: { ...idleActions, openDiagnosticsFolder },
    });
    await m.user.click(folder());
    expect(openDiagnosticsFolder).toHaveBeenCalledTimes(1);
    expect(folder()).toHaveAttribute('aria-disabled', 'true');
    await m.user.click(folder());
    expect(openDiagnosticsFolder).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer.resolve();
      await answer.promise;
    });
    expect(folder()).not.toHaveAttribute('aria-disabled');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('says when the diagnostics folder could not be shown, and lets the person try again', async () => {
    const openDiagnosticsFolder = vi
      .fn<() => Promise<void>>()
      .mockRejectedValueOnce(new Error('the diagnostics folder was not shown: server-mode'))
      .mockResolvedValue();
    const { m } = await openPrivacy(SETTINGS_LEVEL, {
      actions: { ...idleActions, openDiagnosticsFolder },
    });
    await m.user.click(folder());
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Couldn’t open the diagnostics folder.',
    );
    await m.user.click(folder());
    await settle(m.clock);
    expect(openDiagnosticsFolder).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole('alert')).toBeNull();
  });
});

describe('a secret the host refused, under Export Endpoint', () => {
  async function refuseHeader(m: Mounted): Promise<void> {
    m.host.next.commit = async () => Promise.reject(new Error('refused'));
    await m.user.type(screen.getByLabelText('Auth header'), `${SENTINEL}{Enter}`);
    await settle(m.clock);
  }

  function formOf(m: Mounted) {
    const state = m.session.getState();
    if (state.phase !== 'ready') {
      throw new Error('not ready');
    }

    return state.form;
  }

  it('is gone from the form when Export Endpoint folds: reopened, the field is empty and Enter sends nothing', async () => {
    const { m } = await openPrivacy(SETTINGS_LEVEL, { stored: { [HEADER]: false } });
    await openAdvanced(m);
    await refuseHeader(m);
    const form = formOf(m);
    expect(form.field(HEADER)?.secret).toEqual({ presence: 'unset', changed: true });
    // Folding moves the focus out of the field, which sends the text again; the host refuses it again.
    m.host.next.commit = async () => Promise.reject(new Error('refused'));
    await m.user.click(advanced());
    await settle(m.clock);
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    expect(form.stats().secrets).toBe(0);
    expect(form.field(HEADER)?.secret).toEqual({ presence: 'unset', changed: false });
    await openAdvanced(m);
    expect(screen.getByLabelText('Auth header')).toHaveValue('');
    expect(document.documentElement.outerHTML).not.toContain(SENTINEL);
    const sent = m.host.calls.commit.length;
    await m.user.click(screen.getByLabelText('Auth header'));
    await m.user.keyboard('{Enter}');
    await settle(m.clock);
    expect(m.host.calls.commit.length).toBe(sent);
  });

  it('leaves a saved header saved and the other fields as they are', async () => {
    const { m } = await openPrivacy(SETTINGS_LEVEL, {
      values: { 'telemetry.endpoint': 'localhost:4318' },
      stored: { [HEADER]: true },
    });
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    await m.user.click(screen.getByRole('button', { name: /Replace/ }));
    await refuseHeader(m);
    const form = formOf(m);
    expect(form.field(HEADER)?.secret).toEqual({ presence: 'set', changed: true });
    m.host.next.commit = async () => Promise.reject(new Error('refused'));
    await m.user.click(advanced());
    await settle(m.clock);
    expect(form.stats().secrets).toBe(0);
    expect(form.field(HEADER)?.secret).toEqual({ presence: 'set', changed: false });
    await openAdvanced(m);
    expect(screen.getByLabelText('Auth header')).toHaveAttribute('placeholder', 'Saved · hidden');
    expect(screen.getByRole('textbox', { name: 'OTLP endpoint' })).toHaveValue('localhost:4318');
  });
});

describe('the level the host publishes', () => {
  it('is read only when every field is one the page knows', () => {
    expect(effectiveLevelOf({ level: 'all', locked: false, source: 'settings' })).toEqual({
      level: 'all',
      locked: false,
      source: 'settings',
    });
    expect(effectiveLevelOf({ level: 'all', locked: 'no', source: 'settings' })).toBeUndefined();
    expect(effectiveLevelOf({ level: '', locked: false, source: 'settings' })).toBeUndefined();
    expect(effectiveLevelOf({ level: 'all', locked: false, source: 'plugin' })).toBeUndefined();
    expect(
      effectiveLevelOf({ level: 'off', locked: false, source: 'remote', policyWarning: '' }),
    ).toEqual({ level: 'off', locked: false, source: 'remote' });
    expect(
      effectiveLevelOf({ level: 'all', locked: false, source: 'settings', policyWarning: 'x' }),
    ).toEqual({ level: 'all', locked: false, source: 'settings', policyWarning: 'x' });
    expect(effectiveLevelOf(null)).toBeUndefined();
    expect(effectiveLevelOf('all')).toBeUndefined();
  });
});
