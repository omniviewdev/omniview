import { vi } from 'vitest';
import type {
  Binding,
  CatalogSignal,
  Catalogue,
  Datasource,
  DatasourcesClient,
  Form,
  FoundObject,
  FoundSource,
  Health,
  Idle,
  Preference,
  Provider,
  SignIn,
  Target,
  TestResult,
} from './types';

// The host's signals service kept in memory, for the page's tests and its browser checks: invented plugins and sources.

const slot = [{ name: 'token', origins: [] }];
const field = (name: string, display: string, type: string, required = false) => ({
  name,
  display,
  help: '',
  type,
  required,
  choices: [],
});

/** A form with two products, as a plugin built with them answers. */
export const TYPED: Form = {
  fields: [
    field('url', 'Address', 'url', true),
    field('username', 'User name', 'string'),
    field('datasource_uid', 'Data source UID', 'string'),
    field('allow_insecure_http', 'Allow plain HTTP', 'boolean'),
  ],
  credentialSlots: slot,
  types: [
    {
      id: 'metrics',
      name: 'Metrics server',
      description: 'A metrics server you run.',
      icon: 'database',
      kinds: ['series', 'numeric'],
      fields: [
        {
          name: 'url',
          required: true,
          help: 'Where it answers.',
          example: 'https://metrics.example',
        },
        { name: 'username', required: false, help: '', example: '' },
        { name: 'allow_insecure_http', required: false, help: '', example: '' },
      ],
      credentialSlots: ['token'],
      signInRequired: false,
      triesSignIn: true,
    },
    {
      id: 'cloud',
      name: 'Metrics cloud',
      description: 'Hosted metrics.',
      icon: 'cloud',
      kinds: ['series'],
      fields: [
        { name: 'url', required: true, help: '', example: '' },
        { name: 'datasource_uid', required: true, help: '', example: '' },
      ],
      credentialSlots: ['token'],
      signInRequired: true,
      triesSignIn: true,
    },
  ],
};

/** A form of a plugin built before products. */
export const PLAIN: Form = {
  fields: [
    field('url', 'URL', 'url', true),
    { ...field('kind', 'Kind', 'choice'), choices: ['one', 'two'] },
    field('plain', 'Allow plain HTTP', 'boolean'),
  ],
  credentialSlots: slot,
};

export const FIXED: Provider = {
  pluginId: 'alpha',
  name: 'Alpha',
  connections: [{ connection: 'default', name: 'Built in' }],
};
/** A plugin whose connections are listed as its resources' and that takes no datasource. */
export const NATIVE: Provider = { pluginId: 'beta', name: 'Beta', connections: [] };

export const source = (
  id: string,
  name: string,
  type = 'metrics',
  url = 'https://a.example',
  credentialSlot = 'token',
): Datasource => ({ id, name, type, credentialSlot, settings: [{ name: 'url', value: url }] });

export const PASSED: TestResult = {
  ok: true,
  issues: [],
  checks: [
    { step: 'answered', result: 'passed', milliseconds: 34 },
    { step: 'signedIn', result: 'passed' },
    { step: 'hasData', result: 'passed' },
  ],
  sample: {
    name: 'CPU in use',
    unit: 'cores',
    value: 2.9,
    points: [
      { time: 1_000_000, value: 2 },
      { time: 2_000_000, value: 2.9 },
    ],
  },
};

export type World = {
  form?: Form;
  /** The form of one plugin, where it is another than `form`. */
  formOf?: Record<string, Form>;
  saved?: Datasource[];
  providers?: Provider[];
  notRunning?: Idle[];
  /** The kinds a further source could answer for every connection. */
  fills?: string[];
  health?: Health[];
  droppedValues?: number;
  bindings?: Record<string, Binding[]>;
  preferences?: Record<string, Preference[]>;
  signals?: CatalogSignal[];
  /** The catalogue of one connection, where it takes its time or fails. */
  catalogue?: (about: Target) => Promise<readonly CatalogSignal[] | Catalogue>;
  refusal?: (datasource: Datasource) => TestResult | null;
  /** What each connection holds that looks like a source, by `plugin/connection`; a connection that is not here cannot say. */
  found?: Record<string, readonly FoundSource[]>;
  /** The connections whose lists were not read. */
  unread?: readonly string[];
  /** The connections that hold more than they say. */
  more?: readonly string[];
  tried?: (datasource: Datasource, signIn: SignIn | null) => Promise<TestResult>;
  setUp?: (datasource: Datasource, signal?: AbortSignal) => Promise<void>;
  save?: (datasource: Datasource) => Promise<void>;
};

const listening = new Set<() => void>();
const questioned = new Set<(open: boolean) => void>();
const changing = new Set<() => void>();

export function world(over: World = {}) {
  let saved = [...(over.saved ?? [])];
  let health = [...(over.health ?? [])];
  const bindings = new Map(Object.entries(over.bindings ?? {}));
  const keyOf = (target: Target) => `${target.plugin}/${target.connection}`;
  const calls: string[] = [];
  const hidden = new Set<string>();
  const aboutOf = (key: string) => {
    const [pluginId, connection] = key.split('/') as [string, string];
    return { pluginId, connection };
  };

  const client = {
    providers: async () => over.providers ?? [FIXED, NATIVE],
    notRunning: async () => over.notRunning ?? [],
    settings: async (target: Target) => {
      if (target.plugin === NATIVE.pluginId) {
        throw new Error(
          JSON.stringify({
            type: 'about:blank',
            code: 'UNSUPPORTED',
            title: 'Unsupported',
            status: 501,
            detail: 'No datasources.',
          }),
        );
      }

      return over.formOf?.[target.plugin] ?? over.form ?? TYPED;
    },
    list: async (target: Target) => {
      calls.push(`list ${keyOf(target)}`);
      return { datasources: saved, droppedValues: over.droppedValues ?? 0 };
    },
    save: vi.fn(async (_target: Target, datasource: Datasource) => {
      await over.save?.(datasource);
      saved = saved.map((each) => (each.id === datasource.id ? datasource : each));
    }),
    remove: vi.fn(async (_target: Target, id: string) => {
      saved = saved.filter((each) => each.id !== id);
    }),
    test: vi.fn(async (_target: Target, _datasource: Datasource) => PASSED),
    trySource: vi.fn(
      async (
        _target: Target,
        datasource: Datasource,
        signIn: SignIn | null,
        _signal?: AbortSignal,
      ) => (over.tried === undefined ? PASSED : over.tried(datasource, signIn)),
    ),
    setUp: vi.fn(
      async (
        _target: Target,
        datasource: Datasource,
        _signIn: SignIn | null,
        share: ReadonlyArray<{ readonly about: Target }>,
        signal?: AbortSignal,
      ) => {
        await over.setUp?.(datasource, signal);
        const made = { ...datasource, id: 'ds-new' };
        saved = [...saved, made];
        for (const each of share) {
          bindings.set(keyOf(each.about), [
            ...(bindings.get(keyOf(each.about)) ?? []),
            {
              provider: { pluginId: 'alpha', connection: 'default' },
              datasource: made.id,
              values: [],
            },
          ]);
        }

        return made;
      },
    ),
    bindings: async (about: Target) => bindings.get(keyOf(about)) ?? [],
    addBinding: vi.fn(async (about: Target, provider: Target, datasource: string) => {
      bindings.set(keyOf(about), [
        ...(bindings.get(keyOf(about)) ?? []),
        {
          provider: { pluginId: provider.plugin, connection: provider.connection },
          datasource,
          values: [],
        },
      ]);
    }),
    removeBinding: vi.fn(async (about: Target, _provider: Target, datasource: string) => {
      bindings.set(
        keyOf(about),
        (bindings.get(keyOf(about)) ?? []).filter((each) => each.datasource !== datasource),
      );
    }),
    saved: async () => ({
      bindings: [...bindings].flatMap(([key, list]) =>
        list.map((each) => ({ ...each, about: aboutOf(key) })),
      ),
      preferences: Object.entries(over.preferences ?? {}).flatMap(([key, list]) =>
        list.map((each) => ({ ...each, about: aboutOf(key) })),
      ),
    }),
    refusal: async (_target: Target, datasource: Datasource) => over.refusal?.(datasource) ?? null,
    setPreference: vi.fn(async () => undefined),
    catalogue: async (about: Target): Promise<Catalogue> => {
      const answer =
        over.catalogue === undefined ? (over.signals ?? []) : await over.catalogue(about);
      return 'signals' in answer
        ? answer
        : { signals: answer, fills: over.fills ?? [], failures: [] };
    },
    health: async () => health,
    found: vi.fn(async (target: Target) => {
      if (over.unread?.includes(keyOf(target)) === true) {
        throw new Error(
          JSON.stringify({
            type: 'about:blank',
            code: 'FAILED',
            title: 'Failed',
            status: 500,
            detail: 'Not read.',
          }),
        );
      }

      const answer = over.found?.[keyOf(target)];
      if (answer === undefined) {
        throw new Error(
          JSON.stringify({
            type: 'about:blank',
            code: 'UNSUPPORTED',
            title: 'Unsupported',
            status: 501,
            detail: 'Not known.',
          }),
        );
      }

      const sources = answer.filter(
        (each) => !hidden.has(`${keyOf(target)}/${each.type}/${each.where}`),
      );
      return {
        sources,
        more: over.more?.includes(keyOf(target)) === true,
        hidden: answer.length - sources.length,
      };
    }),
    showFound: vi.fn(async (target: Target) => {
      for (const each of hidden) {
        if (each.startsWith(`${keyOf(target)}/`)) {
          hidden.delete(each);
        }
      }
    }),
    hideFound: vi.fn(async (target: Target, objects: readonly FoundObject[]) => {
      for (const each of objects) {
        hidden.add(`${keyOf(target)}/${each.type}/${each.where}`);
      }
    }),
    onQuestion: (listener: (open: boolean) => void) => {
      questioned.add(listener);
      return () => {
        questioned.delete(listener);
      };
    },
    onPlugins: (listener: () => void) => {
      changing.add(listener);
      return () => {
        changing.delete(listener);
      };
    },
    onHealth: (listener: () => void) => {
      listening.add(listener);
      return () => {
        listening.delete(listener);
      };
    },
  } satisfies DatasourcesClient;
  return {
    client,
    calls,
    /** The host put a question to the person, or took it down. */
    asks: (open: boolean) => {
      for (const listener of questioned) {
        listener(open);
      }
    },
    /** The host said that a plugin changed phase. */
    says: () => {
      for (const listener of changing) {
        listener();
      }
    },
    /** The host heard something new of a source. */
    hear: (next: Health[]) => {
      health = next;
      for (const listener of listening) {
        listener();
      }
    },
  };
}

/** The window's tabs, as far as the page reads them: whether one of them holds it. */
export function tabStrip() {
  let state: { order: string[]; tabs: Record<string, unknown> } = {
    order: ['t'],
    tabs: { t: { location: { route: { plugin: 'host', contribution: 'data-sources' } } } },
  };
  const listeners = new Set<() => void>();
  let unsaved = false;
  return {
    /** Whether the page marked its tab as holding what a close would lose. */
    marked: () => unsaved,
    tabs: {
      setUnsaved: (_id: string, value: boolean) => {
        unsaved = value;
      },
      getSnapshot: () => state,
      subscribe: (listener: () => void) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
    },
    close: () => {
      state = { order: [], tabs: {} };
      for (const listener of listeners) {
        listener();
      }
    },
  };
}
