import { category, setting } from '../../../shell/settings/model/testing';
import type { HostCommit, HostSnapshot } from '../../../shell/settings/model/types';
import {
  OVERRIDES_SETTING,
  VISUAL_SETTING,
  type VisualCatalog,
  type VisualPack,
  type VisualPackRule,
  type VisualRule,
  type VisualSettingsClient,
} from './rules';

// Test support: a pack as the engine sends one, and a host that stores the document in memory. Invented names (Acme, widgets).

export const PACK_IMAGE = 'c'.repeat(64);
const OWNER = 'acme/charts';

/** The rules of one product: for the resource, and for each part by a fact of another name. */
export function product(
  id: string,
  values: readonly string[],
  over: Partial<VisualPackRule> = {},
): readonly VisualPackRule[] {
  const of = (part?: string): VisualPackRule => ({
    id: `${OWNER}/${id}${part === undefined ? '' : `/${part}`}`,
    group: `${OWNER}/${id}`,
    target: { provider: 'acme', type: '*' },
    when: [{ field: part === undefined ? 'mainModel' : 'model', op: 'in', values }],
    ...(part === undefined ? { propagate: true } : { part }),
    style: {
      id: 0,
      src: `/_visuals/${PACK_IMAGE}.png`,
      mode: 'image',
      tone: 'orange',
      identity: id.split('/').at(-1),
    },
    asset: PACK_IMAGE,
    order: 7,
    matches: 0,
    ...over,
  });
  return [of(), of('wheel'), of('door')];
}

export const PACK: VisualPack = {
  id: OWNER,
  plugin: 'acme',
  enabled: true,
  rules: [
    ...product('model/rover', ['rover', 'rover-se'], { matches: 3 }),
    ...product('model/rover/rover-sport', ['rover-sport']),
    ...product('model/comet', ['parts.example/comet']),
  ],
  types: [
    {
      target: { provider: 'acme', type: 'acme:widgets' },
      label: 'Widget',
      style: { id: 0, src: `/_visuals/${'d'.repeat(64)}.png`, mode: 'mask', tone: 'blue' },
      asset: 'd'.repeat(64),
      matches: 2,
    },
  ],
  issues: [],
};

export const CATALOG: VisualCatalog = {
  targets: [
    {
      provider: 'acme',
      type: 'acme:widgets',
      label: 'Widget',
      facts: [
        { name: 'name', kind: 'string' },
        { name: 'mainModel', kind: 'string' },
      ],
      parts: ['door', 'wheel'],
    },
  ],
  connections: [],
  folders: [],
  packs: [PACK],
  userMatches: {},
  userIssues: [],
  overrideIssues: [],
};

export const documentText = (revision: number, ...rules: readonly VisualRule[]): string =>
  JSON.stringify({ version: 2, revision, rules });

export function hostWith(initial: string, others = '{"version":1}') {
  let stored = initial;
  let overrides = others;
  const commits: string[] = [];
  const held: { wait: Promise<unknown> | undefined; lose?: boolean } = { wait: undefined };
  const changed = new Set<Parameters<VisualSettingsClient['onChanged']>[0]>();
  const snapshot = (): HostSnapshot => ({
    categories: {
      resourceVisuals: category('resourceVisuals', 'Resource Visuals', '', 'paintbrush', [
        setting('configuration', 'text', 'Resource visual rules', '', stored),
        setting('overrides', 'text', 'Changed packs', '', overrides),
      ]),
    },
  });
  const client: VisualSettingsClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      await held.wait;
      const [text, changes] = [values[VISUAL_SETTING], values[OVERRIDES_SETTING]];
      if (typeof text === 'string') {
        const of = (document: string) => (JSON.parse(document) as { revision: number }).revision;
        if (of(text) !== of(stored) + 1) {
          throw new Error('Visual rules changed in another window. Review them and try again.');
        }

        commits.push(text);
        stored = text;
      }

      if (typeof changes === 'string') {
        overrides = changes;
      }

      if (held.lose === true) {
        throw new Error('The connection to the host was lost.');
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: (listener) => {
      changed.add(listener);
      return () => {
        changed.delete(listener);
      };
    },
  };
  return {
    client,
    commits,
    /** The overrides as the host has them. */
    overrides: () => overrides,
    /** Holds the commits until the promise settles. `lose`: what is written is taken, and the answer lost. */
    holding: held,
    /** Another window writes, and this one is told unless `quietly`. */
    elsewhere: (text: string, quietly = false) => {
      stored = text;
      if (!quietly) {
        for (const listener of changed) {
          listener({ kind: 'host', categories: ['resourceVisuals'] });
        }
      }
    },
  };
}
