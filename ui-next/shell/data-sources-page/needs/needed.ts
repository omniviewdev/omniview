import { parseAppError } from '../../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../../../plugins/host/connections';
import { givesOf, keyOf, nameOf, standingOf, typeOf, type Standing } from '../model';
import type { Binding, Datasource, DatasourcesClient, Form, Provider, Target } from '../types';

// What a chart that needs a source says to the connection it is read in: that one can be added, or a saved one used, how the one it has fails, or nothing. It asks the host only what it must, and each connection once. A need that cannot be read is
// thrown, and never taken for nothing to say.

/** A source that is saved and that the connection does not read from yet. */
export type Offer = { readonly name: string; readonly target: Target; readonly id: string };

export type Need =
  | { readonly kind: 'none' }
  | { readonly kind: 'add'; readonly use?: Offer | undefined }
  | { readonly kind: 'unwell'; readonly name: string; readonly standing: Standing; readonly target: Target; readonly id: string };

const NOTHING: Need = { kind: 'none' };

/** How long each asking waits again for a connection that runs another operation, or a host that was asked too much. */
export const DELAYS: readonly number[] = [200, 600, 1800];

async function patient<T>(delays: readonly number[], call: () => Promise<T>): Promise<T> {
  for (const delay of delays) {
    try {
      return await call();
    } catch (error) {
      const { status } = parseAppError(error);
      if (status !== 503 && status !== 429) {
        throw error;
      }

      await new Promise((resolve) => {
        setTimeout(resolve, delay);
      });
    }
  }

  return call();
}

/** Whether a source of these kinds draws a history of numbers. */
const gives = (kinds: readonly string[]): boolean => givesOf(kinds).some(({ label }) => label === 'Metrics');

/** A plugin built before products says no kinds: a source it saved may give numbers, and nothing says that a new one would. */
const draws = (form: Form, datasource: Datasource): boolean => {
  const type = typeOf(form, datasource);
  return type === undefined || gives(type.kinds);
};

type Keeper = { readonly target: Target; readonly provider: Provider };

const keepersOf = (providers: readonly Provider[], connections: readonly HostConnection[], about: Target): readonly Keeper[] => providers
  .filter((provider) => provider.pluginId !== about.plugin)
  .flatMap((provider): Keeper[] => (provider.connections.length > 0
    ? provider.connections.map(({ connection }) => ({ target: { plugin: provider.pluginId, connection }, provider }))
    : connections.filter((each) => each.plugin === provider.pluginId).map((each) => ({ target: { plugin: each.plugin, connection: each.key }, provider }))));

const boundTo = (keeper: Keeper, binding: Binding): boolean => keeper.target.plugin === binding.provider.pluginId && keeper.target.connection === binding.provider.connection;

export async function needOf(client: DatasourcesClient, connections: readonly HostConnection[], about: Target, delays: readonly number[] = DELAYS): Promise<Need> {
  const ask = async <T>(call: () => Promise<T>): Promise<T> => patient(delays, call);
  const [providers, bindings] = await Promise.all([ask(async () => client.providers()), ask(async () => client.bindings(about))]);
  // A plugin that serves no signals reads no source.
  if (!providers.some((provider) => provider.pluginId === about.plugin)) {
    return NOTHING;
  }

  const keepers = keepersOf(providers, connections, about);
  const formOf = new Map(await Promise.all(keepers.map(async (keeper) => [keyOf(keeper.target), await ask(async () => client.settings(keeper.target)).catch((error: unknown) => {
    // A plugin that takes no source has no form.
    if (parseAppError(error).code === 'UNSUPPORTED') {
      return undefined;
    }

    throw error;
  })] as const)));
  // The host runs one operation of a connection at a time: its sources are listed once, however many of them are shared.
  const lists = new Map<string, Promise<readonly Datasource[]>>();
  const listed = async (keeper: Keeper): Promise<readonly Datasource[]> => {
    const key = keyOf(keeper.target);
    const made = lists.get(key) ?? ask(async () => client.list(keeper.target)).then(({ datasources }) => datasources);
    lists.set(key, made);
    return made;
  };

  const fillable = (): boolean => keepers.some((keeper) => formOf.get(keyOf(keeper.target))?.types?.some((type) => gives(type.kinds)) === true);

  let own = false;
  let missing = false;
  const shared = await Promise.all(bindings.map(async (binding) => {
    const keeper = keepers.find((each) => boundTo(each, binding));
    if (keeper === undefined) {
      missing = true;
      return [];
    }

    const form = formOf.get(keyOf(keeper.target));
    if (form === undefined) {
      // A connection that takes no source is bound for what it has of its own.
      own = true;
      return [];
    }

    return (await listed(keeper))
      .filter((datasource) => (binding.datasource === '' || datasource.id === binding.datasource) && draws(form, datasource))
      .map((datasource) => ({ keeper, datasource }));
  }));
  const held = shared.flat();
  if (held.length === 0) {
    if (missing) {
      // Something is shared that cannot be looked at, as of a plugin that does not run: there is a source, and no more is known.
      throw new Error('a shared source cannot be read');
    }

    if (own || !fillable()) {
      return NOTHING;
    }

    // One that is saved is offered before a new address is asked for. Only a product says that it gives numbers.
    const saved = await Promise.all(keepers.map(async (keeper) => {
      const form = formOf.get(keyOf(keeper.target));
      return form?.types === undefined ? [] : (await listed(keeper)).filter((datasource) => typeOf(form, datasource) !== undefined && draws(form, datasource)).map((datasource) => ({ keeper, datasource }));
    }));
    const [first] = saved.flat();
    return { kind: 'add', use: first === undefined ? undefined : { name: nameOf(first.datasource.name), target: first.keeper.target, id: first.datasource.id } };
  }

  const health = await ask(async () => client.health());
  const stood = held.map(({ keeper, datasource }) => ({
    keeper,
    datasource,
    standing: standingOf({
      health: health.find((each) => each.pluginId === keeper.target.plugin && each.connection === keeper.target.connection && each.datasource === datasource.id),
      signsIn: datasource.credentialSlot !== '',
      tested: undefined,
      savedUntested: false,
      signInMissing: false,
    }),
  }));
  const [first] = stood;
  // While one of them reads, or is not read yet, the chart is its own.
  const failing = stood.every(({ standing }) => standing.role === 'error' || standing.role === 'attention');
  return first !== undefined && failing ? { kind: 'unwell', name: nameOf(first.datasource.name), standing: first.standing, target: first.keeper.target, id: first.datasource.id } : NOTHING;
}
