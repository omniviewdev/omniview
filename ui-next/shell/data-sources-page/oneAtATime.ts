import type { DatasourcesClient, Target } from './types';

const nothing = (): void => undefined;

/** `client` for a whole page: the host runs one operation of a connection at a time, so each call that is one waits for those before it on every connection it takes. */
export function oneAtATime(client: DatasourcesClient): DatasourcesClient {
  const lines = new Map<string, Promise<void>>();
  const after = async <T>(targets: readonly Target[], call: () => Promise<T>): Promise<T> => {
    const keys = targets.map((target) => JSON.stringify([target.plugin, target.connection]));
    const made = Promise.all(keys.map(async (key) => lines.get(key))).then(call);
    const done = made.then(nothing, nothing);
    for (const key of keys) {
      lines.set(key, done);
    }

    return made;
  };

  return {
    ...client,
    addBinding: async (about, provider, datasource, values) => after([about, provider], async () => client.addBinding(about, provider, datasource, values)),
    settings: async (target) => after([target], async () => client.settings(target)),
    found: async (target) => after([target], async () => client.found(target)),
    list: async (target) => after([target], async () => client.list(target)),
    save: async (target, datasource) => after([target], async () => client.save(target, datasource)),
    remove: async (target, id) => after([target], async () => client.remove(target, id)),
    test: async (target, datasource, signal) => after([target], async () => client.test(target, datasource, signal)),
    trySource: async (target, datasource, signIn, signal) => after([target], async () => client.trySource(target, datasource, signIn, signal)),
    setUp: async (target, datasource, signIn, share, signal) => after([target, ...share.map((each) => each.about)], async () => client.setUp(target, datasource, signIn, share, signal)),
  };
}
