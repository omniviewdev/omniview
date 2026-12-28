import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';
import { onHostCategories } from '../settings/changes';
import {
  createHostDocument,
  runtimeHostDocumentClient,
  type HostDocument,
  type HostDocumentClient,
} from '../settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../settings/layoutReset';
import { createKeymapBindings, KEYMAP_DOCUMENT, type KeymapBindings } from './bindings';

// The window's readers of the host's settings follow the categories they read (`settings/changed` names the ones a commit wrote to): the keymap is woken by a commit of `keymap` and by no other, and a commit of `keymap` wakes no reader of
// another category. Everything between the host's event and the reader is the production code: the runtime's `Events`, `changeOf`, the document client and the store. Only the transport is held by the test, as a host that applies a
// commit as the guards do (the revision is the stored one plus one) and says what it wrote to as `backend/pkg/settings` does: the sorted ids of the categories, once each.

const host = vi.hoisted(() => {
  const heard = new Set<(event: { readonly data?: unknown }) => void>();
  return {
    heard,
    held: new Map<string, string>(),
    snapshot: vi.fn<(scope: unknown) => Promise<unknown>>(),
    commit:
      vi.fn<(scope: unknown, values: Readonly<Record<string, unknown>>) => Promise<unknown>>(),
    On: (name: string, listener: (event: { readonly data?: unknown }) => void) => {
      if (name !== 'settings/changed') {
        return () => undefined;
      }

      heard.add(listener);
      return () => {
        heard.delete(listener);
      };
    },
    say: (data: unknown) => {
      for (const listener of [...heard]) {
        listener({ data });
      }
    },
  };
});

vi.mock('@omniviewdev/runtime/api', () => ({
  PluginManager: {},
  SettingsService: { GetSnapshot: host.snapshot, Commit: host.commit, Validate: vi.fn() },
  WindowClient: {},
}));
vi.mock('@omniviewdev/runtime/runtime', () => ({
  Events: { On: host.On },
  onEventsReconnect: () => () => undefined,
}));

/** What the host holds of the two documents at the start: nothing chosen, at revision 0. */
const START = {
  'keymap.bindings': '{"version":2,"revision":0,"active":"omniview","schemes":[]}',
  'layout.document': '{"version":1,"revision":0,"lists":{},"details":{},"chrome":{}}',
} as const;

/** What the host answers to a commit that it refuses: the words of the real one, which carry no code. */
const REFUSED = 'Settings could not be saved. Check the values and try again.';

const snapshotOf = () => ({
  categories: Object.fromEntries(
    Object.keys(START).map((id) => {
      const [category = '', setting = ''] = id.split('.');
      return [
        category,
        {
          id: category,
          label: category,
          description: '',
          icon: '',
          settings: {
            [setting]: {
              id: setting,
              label: setting,
              description: '',
              type: 'text',
              value: host.held.get(id),
            },
          },
        },
      ];
    }),
  ),
});

const revisionOf = (text: string | undefined): number => {
  const parsed: unknown = JSON.parse(text ?? 'null');
  return typeof parsed === 'object' &&
    parsed !== null &&
    'revision' in parsed &&
    typeof parsed.revision === 'number'
    ? parsed.revision
    : -1;
};

/** Lets what is waiting on a settled promise run. */
const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

beforeEach(() => {
  host.held = new Map(Object.entries(START));
  host.snapshot.mockImplementation(async () => snapshotOf());
  host.commit.mockImplementation(async (_scope, values) => {
    const taken = Object.entries(values).map(([id, text]) => {
      if (typeof text !== 'string' || revisionOf(text) !== revisionOf(host.held.get(id)) + 1) {
        throw new Error(REFUSED);
      }

      return [id, text] as const;
    });
    for (const [id, text] of taken) {
      host.held.set(id, text);
    }

    const categories = [...new Set(taken.map(([id]) => id.split('.')[0]))].sort();
    queueMicrotask(() => {
      host.say({ kind: 'host', categories });
    });
    return { snapshot: snapshotOf(), applied: true, uncertain: false, message: '' };
  });
});

afterEach(() => {
  host.heard.clear();
  vi.clearAllMocks();
});

type Readers = {
  /** How many times each document asked the host for its snapshot since the last `reset`. */
  readonly asked: { keymap: number; layout: number };
  /** The page of the plugin registry, which reads the `developer` category. */
  readonly registry: Mock<() => void>;
  readonly keymap: KeymapBindings;
  readonly layout: HostDocument;
  readonly reset: () => void;
};

/** The document client of one reader, counting its questions to the host. */
function counting(ask: () => void): HostDocumentClient {
  const base = runtimeHostDocumentClient();
  return {
    ...base,
    snapshot: async () => {
      ask();
      return base.snapshot();
    },
  };
}

/** The window's readers of three categories, listening, each with the first answer in. */
async function listening(): Promise<Readers> {
  const asked = { keymap: 0, layout: 0 };
  const registry = vi.fn<() => void>();
  const keymap = createKeymapBindings(
    createHostDocument(
      counting(() => {
        asked.keymap += 1;
      }),
      KEYMAP_DOCUMENT,
    ),
    { platform: 'mac', nativeWindow: true },
  );
  const layout = createHostDocument(
    counting(() => {
      asked.layout += 1;
    }),
    LAYOUT_DOCUMENT,
  );
  keymap.subscribe(() => undefined);
  layout.subscribe(() => undefined);
  onHostCategories({ On: host.On }, ['developer'], registry);
  await flush();
  expect(asked).toEqual({ keymap: 1, layout: 1 });
  const reset = (): void => {
    asked.keymap = 0;
    asked.layout = 0;
    registry.mockClear();
  };

  reset();
  return { asked, registry, keymap, layout, reset };
}

describe('the keymap follows its own category', () => {
  it('is asked again for a commit that wrote to it, and for no commit that did not', async () => {
    const { asked, registry } = await listening();
    for (const data of [
      { kind: 'host', categories: ['layout'] },
      { kind: 'host', categories: ['terminal', 'appearance'] },
      { kind: 'host', categories: [] },
      { kind: 'host' },
      { kind: 'host', categories: 'keymap' },
      { kind: 'plugin', pluginId: 'example' },
      { kind: 'connection', pluginId: 'example' },
    ]) {
      host.say(data);
    }

    await flush();
    // Only the layout was asked, by the one event that named it.
    expect(asked).toEqual({ keymap: 0, layout: 1 });
    expect(registry).not.toHaveBeenCalled();

    host.say({ kind: 'host', categories: ['keymap'] });
    await flush();
    expect(asked).toEqual({ keymap: 1, layout: 1 });
    host.say({ kind: 'host', categories: ['layout', 'keymap'] });
    await flush();
    expect(asked).toEqual({ keymap: 2, layout: 2 });
  });

  it('wakes no reader of another category by its own commit, and is not woken by theirs', async () => {
    const { asked, registry, keymap, layout, reset } = await listening();
    expect(await layout.swap('0', { version: 1, lists: {}, details: {}, chrome: {} })).toEqual({
      kind: 'swapped',
    });
    await flush();
    // The layout commit is the layout's alone.
    expect(asked).toEqual({ keymap: 0, layout: 1 });
    expect(registry).not.toHaveBeenCalled();
    reset();

    expect(await keymap.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBeUndefined();
    await flush();
    // The keymap commit is the keymap's alone: its own echo asks once, and neither the layout nor the registry is woken.
    expect(asked).toEqual({ keymap: 1, layout: 0 });
    expect(registry).not.toHaveBeenCalled();
    expect(keymap.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');
    expect(host.commit).toHaveBeenLastCalledWith(
      { kind: 'host' },
      { 'keymap.bindings': expect.any(String) },
    );
    expect(JSON.parse(host.held.get('keymap.bindings') ?? 'null')).toEqual({
      version: 2,
      revision: 1,
      active: 'user-1',
      schemes: [
        {
          id: 'user-1',
          title: 'Omniview copy',
          parent: 'omniview',
          bindings: [{ command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] }],
          actions: [],
        },
      ],
    });
  });
});
