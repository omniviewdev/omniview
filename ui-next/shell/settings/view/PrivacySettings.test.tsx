import { act, screen } from '@testing-library/react';
import type { PropsWithChildren } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { mount, settle, teardown, type Mounted } from '../testing';
import { effectiveLevelOf, LevelReaderContext, type EffectiveLevel, type LevelReader } from './telemetryLevel';

// The Privacy & diagnostics page over the real session and form, with a host in memory and a level reader the test drives: the first read and the
// `telemetry/level` events the host publishes after it.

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

async function openPrivacy(first: EffectiveLevel | undefined, options: { readonly values?: Record<string, unknown>; readonly stored?: Record<string, boolean> } = {}) {
  const fake = fakeReader(first);
  const wrapper = ({ children }: PropsWithChildren) => <LevelReaderContext value={fake.reader}>{children}</LevelReaderContext>;
  const m = await mount({ ...options, wrapper });
  await m.user.click(screen.getByRole('treeitem', { name: 'Privacy & diagnostics' }));
  await settle(m.clock);
  return { m, ...fake };
}

const advanced = () => screen.getByRole('button', { name: 'Advanced' });
const levelNote = () => document.querySelector('[data-settings-part="level-note"]');

async function openAdvanced(m: Mounted): Promise<void> {
  if (advanced().getAttribute('aria-expanded') !== 'true') {
    await m.user.click(advanced());
  }
}

describe('the Privacy page', () => {
  it('leads with what Omniview shares and keeps the self-hosted fields folded under Advanced', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    expect(screen.getByRole('region', { name: 'Privacy & diagnostics' })).toBeInTheDocument();
    expect(document.querySelector('[data-settings-row="telemetry.level"]')).not.toBeNull();
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    expect(document.querySelector('[data-settings-row="telemetry.endpoint"]')).toBeNull();
    await openAdvanced(m);
    const rows = [...document.querySelectorAll<HTMLElement>('[data-settings-part="advanced"] [data-settings-row]')].map((row) => row.dataset.settingsRow);
    expect(rows).toEqual(['telemetry.endpoint', 'telemetry.endpoint_header', 'telemetry.profiling', 'telemetry.deployment_tag']);
    expect(levelNote()).toBeNull();
  });

  it('sends the level the person picks to the host, as the one setting', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    await m.user.selectOptions(screen.getByRole('combobox', { name: 'What Omniview shares' }), 'Crashes and errors');
    await settle(m.clock);
    expect(m.host.calls.commit).toEqual([{ 'telemetry.level': 'error' }]);
  });

  it('opens Advanced by itself when an endpoint is already set up', async () => {
    await openPrivacy({ level: 'all', locked: false, source: 'settings' }, { values: { 'telemetry.endpoint': 'localhost:4318', 'telemetry.level': 'all' } });
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Endpoint' })).toHaveValue('localhost:4318');
  });

  it('says when the organization fixes the level, and the choice cannot be changed', async () => {
    await openPrivacy({ level: 'crash', locked: true, source: 'policy' });
    expect(levelNote()).toHaveTextContent('Set by your organization.');
    expect(levelNote()).toHaveTextContent('Your organization\'s policy sets what Omniview shares to Crash reports.');
    expect(screen.getByRole('combobox', { name: 'What Omniview shares' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('says when the organization only caps the level, and the choice stays the person\'s', async () => {
    await openPrivacy({ level: 'error', locked: false, source: 'policy' });
    expect(levelNote()).toHaveTextContent('Limited by your organization');
    expect(levelNote()).toHaveTextContent('allows no more than Crashes and errors');
    expect(screen.getByRole('combobox', { name: 'What Omniview shares' })).not.toHaveAttribute('aria-disabled');
  });

  it('says when an environment variable sets the level for this session', async () => {
    await openPrivacy({ level: 'off', locked: false, source: 'env' });
    expect(levelNote()).toHaveTextContent('An environment variable sets what Omniview shares to Off until Omniview restarts.');
  });

  it('follows the level the host publishes after the first read, and stops listening when it is gone', async () => {
    const { m, publish, listening } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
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

  it('opens Advanced for a search result in it, and puts the focus on that setting', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'Deployment tag{Enter}');
    expect(advanced()).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Deployment tag' })).toHaveFocus();
  });

  it('can fold Advanced again after a search opened it', async () => {
    const { m } = await openPrivacy({ level: 'local', locked: false, source: 'settings' });
    await m.user.type(screen.getByRole('searchbox', { name: 'Search settings' }), 'Deployment tag{Enter}');
    await m.user.click(advanced());
    expect(advanced()).toHaveAttribute('aria-expanded', 'false');
  });
});

describe('the level the host publishes', () => {
  it('is read only when every field is one the page knows', () => {
    expect(effectiveLevelOf({ level: 'all', locked: false, source: 'settings' })).toEqual({ level: 'all', locked: false, source: 'settings' });
    expect(effectiveLevelOf({ level: 'all', locked: 'no', source: 'settings' })).toBeUndefined();
    expect(effectiveLevelOf({ level: '', locked: false, source: 'settings' })).toBeUndefined();
    expect(effectiveLevelOf({ level: 'all', locked: false, source: 'plugin' })).toBeUndefined();
    expect(effectiveLevelOf(null)).toBeUndefined();
    expect(effectiveLevelOf('all')).toBeUndefined();
  });
});
