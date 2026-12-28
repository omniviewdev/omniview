import { describe, expect, it } from 'vitest';
import type { PageTab } from '../../../shell';
import { draftPageOf } from './draftPageOf';
import type { PluginEntry } from '../../loader/pluginStore';

// A view that one plugin adds to the pages of others keeps what is typed at each by its place: two owners are two places.

const ready = (id: string) =>
  ({
    id,
    phase: 'ready',
    contribution: {
      pages: {
        overview: { kind: 'overview' },
        widget: { kind: 'detail', definition: { identity: { params: ['name'] } } },
      },
    },
  }) as unknown as PluginEntry;

const tabAt = (plugin: string, contribution: string) =>
  ({
    id: 'tab',
    location: {
      route: { plugin, contribution, params: { connection: 'default', name: 'web' } },
      key: `${plugin}:${contribution}`,
    },
  }) as unknown as PageTab;

describe('where a text typed on a page is kept', () => {
  it.each(['overview', 'widget'])(
    'is the page of its own plugin, also where two plugins name a %s page and a connection alike',
    (page) => {
      const entries = [ready('a'), ready('d')];
      expect(draftPageOf(entries, tabAt('a', page))).not.toBe(
        draftPageOf(entries, tabAt('d', page)),
      );
    },
  );
});
