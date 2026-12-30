import {
  PLACEMENTS,
  SETTINGS_EDITOR_V2_POINT_ID as EDITOR,
  SETTINGS_PAGE_V1_POINT_ID as PAGE,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { describe, expect, it } from 'vitest';
import { admitSettingsViews } from './settingsViews';

const Component = () => null;
const editor = (id: unknown, version: unknown = 2) => ({
  extensionPointId: EDITOR,
  registration: {
    id: String(id),
    label: 'x',
    value: { schemaVersion: version, id, editor: Component },
  },
});
const page = (id: unknown, version: unknown = 1) => ({
  extensionPointId: PAGE,
  registration: {
    id: String(id),
    label: 'x',
    value: { schemaVersion: version, id, page: Component },
  },
});

describe('what a bundle may register for Settings', () => {
  it('admits a well formed editor and page, and ignores every other point and a bundle with none', () => {
    const found = admitSettingsViews({
      extensionRegistrations: [
        editor('swatch'),
        page('fancy'),
        {
          extensionPointId: 'omniview/settings/editor',
          registration: { value: { schemaVersion: 1 } },
        },
      ],
    });
    expect([...found.editors.keys()]).toEqual(['swatch']);
    expect([...found.pages.keys()]).toEqual(['fancy']);
    expect(found.problems).toEqual([]);
    expect(admitSettingsViews({}).editors.size).toBe(0);
    expect(admitSettingsViews(undefined).problems).toEqual([]);
    expect(admitSettingsViews({ extensionRegistrations: 'no' }).problems).toHaveLength(1);
  });

  it('leaves out the entry with the wrong schema version, an id with a separator or a path in it, or no component', () => {
    const found = admitSettingsViews({
      extensionRegistrations: [
        editor('a', 1),
        editor('a:b'),
        editor('../x'),
        editor(''),
        page('p', 2),
        {
          extensionPointId: PAGE,
          registration: { value: { schemaVersion: 1, id: 'q', page: 'text' } },
        },
      ],
    });
    expect(found.editors.size + found.pages.size).toBe(0);
    expect(found.problems).toHaveLength(6);
  });

  it('draws neither of two views registered under one id', () => {
    const found = admitSettingsViews({
      extensionRegistrations: [editor('same'), editor('same'), editor('same')],
    });
    expect(found.editors.size).toBe(0);
    expect(found.problems.filter((problem) => problem.includes('twice'))).toHaveLength(1);
  });

  it('keeps no more views than the placement allows a contributor', () => {
    const caps = PLACEMENTS['settings-editor'].caps.contributor;
    const found = admitSettingsViews({
      extensionRegistrations: Array.from({ length: caps + 3 }, (_, index) =>
        editor(`e${String(index)}`),
      ),
    });
    expect(found.editors.size).toBe(caps);
    expect(found.problems).toHaveLength(3);
  });

  it('draws neither of two views under one id even when the second comes after the cap was reached', () => {
    const caps = PLACEMENTS['settings-editor'].caps.contributor;
    const ids = Array.from({ length: caps }, (_, index) => `e${String(index)}`);
    const found = admitSettingsViews({
      extensionRegistrations: [...ids.map((id) => editor(id)), editor('e0')],
    });
    expect([...found.editors.keys()]).toEqual(ids.slice(1));
    expect(found.problems).toHaveLength(1);
  });

  it('survives an exports object that throws when read', () => {
    const hostile = Object.defineProperty({}, 'extensionRegistrations', {
      get: () => {
        throw new Error('no');
      },
    });
    expect(admitSettingsViews(hostile).problems).toEqual([
      'extensionRegistrations could not be read.',
    ]);
  });
});
