import { expect, it, vi } from 'vitest';
import { releases } from 'virtual:releases';
import pages from '../../../../.changes/pages.json';
import '../PluginHost';
import { pageOfTarget } from '../../../shell/settings/model/target';
import type { TabsStore } from '../../../shell';
import { allHostPages } from '../../../shell/hostPages';
import { openerOf } from './opener';

const tabs = {} as unknown as TabsStore;

it('every page that a change can name is one of this window or of Settings', () => {
  const ids = allHostPages().map(({ id }) => id);
  for (const [name, target] of Object.entries(pages)) {
    expect(ids.includes(target) || pageOfTarget(target) !== undefined, name).toBe(true);
  }

  const named = releases.flatMap(({ changes }) =>
    changes.flatMap(({ open }: { readonly open?: string }) => open ?? []),
  );
  const opener = openerOf({ tabs, openSettings: vi.fn() });
  expect(named.filter((name) => opener(name) === undefined)).toEqual([]);
});

it('opens Settings where the page says, and nothing for a name it does not know', () => {
  const openSettings = vi.fn<(target: string) => void>();
  openerOf({ tabs, openSettings })('Settings > Appearance')?.();
  expect(openSettings).toHaveBeenCalledWith('/settings?category=appearance');
  expect(openerOf({ tabs })('Settings > Appearance')).toBeUndefined();
  expect(openerOf({ tabs, openSettings })('constructor')).toBeUndefined();
});
