import { parseAppError } from '../../../../packages/omniviewdev-runtime/src/errors/parseAppError';
import type { HostConnection } from '../../../plugins/host/connections/types';
import { givesOf, keyOf, makerOf, nameOf, standingOf, typeOf, type Standing } from '../model';
import { DELAYS, patient } from '../patient';
import type {
  Binding,
  Datasource,
  DatasourcesClient,
  Form,
  Health,
  Provider,
  Target,
} from '../types';

// What a chart that needs a source says to the connection it is read in: that one can be added, or a saved one used, how the one it has fails, or nothing. It asks the host only what it must, and each connection once. A need that cannot be read is
// thrown, and never taken for nothing to say.

/** A source that is saved and that the connection does not read from yet. `maker` says which plugin it is from, as the page does of one that is not built in. */
export type Offer = {
  readonly name: string;
  readonly maker: string | undefined;
  readonly target: Target;
  readonly id: string;
};

export type Need =
  | { readonly kind: 'none' }
  | { readonly kind: 'add'; readonly use?: Offer | undefined }
  | {
      readonly kind: 'unwell';
      readonly name: string;
      readonly standing: Standing;
      readonly target: Target;
      readonly id: string;
    };

const NOTHING: Need = { kind: 'none' };

/** Whether a source of these kinds draws a history of numbers. */
const gives = (kinds: readonly string[]): boolean =>
  givesOf(kinds).some(({ label }) => label === 'Metrics');

/** A plugin built before products says no kinds: a source it saved may give numbers, and nothing says that a new one would. */
const draws = (form: Form, datasource: Datasource): boolean => {
  const type = typeOf(form, datasource);
  return type === undefined || gives(type.kinds);
};

type Keeper = { readonly target: Target; readonly provider: Provider; readonly fixed: boolean };

type Held = { readonly keeper: Keeper; readonly datasource: Datasource };

/** How a source stands by what the host has heard of it, which is all that a chart knows. */
const standingIn = (health: readonly Health[], { keeper, datasource }: Held): Standing =>
  standingOf({
    health: health.find(
      (each) =>
        each.pluginId === keeper.target.plugin &&
        each.connection === keeper.target.connection &&
        each.datasource === datasource.id,
    ),
    signsIn: datasource.credentialSlot !== '',
    tested: undefined,
    savedUntested: false,
    signInMissing: false,
  });

const fails = ({ role }: Standing): boolean => role === 'error' || role === 'attention';

const keepersOf = (
  providers: readonly Provider[],
  connections: readonly HostConnection[],
  about: Target,
): readonly Keeper[] =>
  providers
    .filter((provider) => provider.pluginId !== about.plugin)
    .flatMap((provider): Keeper[] =>
      provider.connections.length > 0
        ? provider.connections.map(({ connection }) => ({
            target: { plugin: provider.pluginId, connection },
            provider,
            fixed: true,
          }))
        : connections
            .filter((each) => each.plugin === provider.pluginId)
            .map((each) => ({
              target: { plugin: each.plugin, connection: each.key },
              provider,
              fixed: false,
            })),
    );

const boundTo = (keeper: Keeper, binding: Binding): boolean =>
  keeper.target.plugin === binding.provider.pluginId &&
  keeper.target.connection === binding.provider.connection;

export async function needOf(
  client: DatasourcesClient,
  connections: readonly HostConnection[],
  about: Target,
  delays: readonly number[] = DELAYS,
): Promise<Need> {
  const ask = async <T>(call: () => Promise<T>): Promise<T> => patient(delays, call);
  const [providers, bindings] = await Promise.all([
    ask(async () => client.providers()),
    ask(async () => client.bindings(about)),
  ]);
  // A plugin that serves no signals reads no source.
  if (!providers.some((provider) => provider.pluginId === about.plugin)) {
    return NOTHING;
  }

  const keepers = keepersOf(providers, connections, about);
  const formOf = new Map(
    await Promise.all(
      keepers.map(
        async (keeper) =>
          [
            keyOf(keeper.target),
            await ask(async () => client.settings(keeper.target)).catch((error: unknown) => {
              // A plugin that takes no source has no form.
              if (parseAppError(error).code === 'UNSUPPORTED') {
                return undefined;
              }

              throw error;
            }),
          ] as const,
      ),
    ),
  );
  // The host runs one operation of a connection at a time: its sources are listed once, however many of them are shared.
  const lists = new Map<string, Promise<readonly Datasource[]>>();
  const listed = async (keeper: Keeper): Promise<readonly Datasource[]> => {
    const key = keyOf(keeper.target);
    const made =
      lists.get(key) ??
      ask(async () => client.list(keeper.target)).then(({ datasources }) => datasources);
    lists.set(key, made);
    return made;
  };

  const fillable = (): boolean =>
    keepers.some(
      (keeper) =>
        formOf.get(keyOf(keeper.target))?.types?.some((type) => gives(type.kinds)) === true,
    );

  let own = false;
  let missing = false;
  const shared = await Promise.all(
    bindings.map(async (binding) => {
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
        .filter(
          (datasource) =>
            (binding.datasource === '' || datasource.id === binding.datasource) &&
            draws(form, datasource),
        )
        .map((datasource) => ({ keeper, datasource }));
    }),
  );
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
    const saved = await Promise.all(
      keepers.map(async (keeper) => {
        const form = formOf.get(keyOf(keeper.target));
        return form?.types === undefined
          ? []
          : (await listed(keeper))
              .filter(
                (datasource) => typeOf(form, datasource) !== undefined && draws(form, datasource),
              )
              .map((datasource) => ({ keeper, datasource }));
      }),
    );
    // One that reads, else one that was not read yet; never one that fails.
    const health = saved.flat().length === 0 ? [] : await ask(async () => client.health());
    const usable = saved
      .flat()
      .map((each) => ({ ...each, standing: standingIn(health, each) }))
      .filter(({ standing }) => !fails(standing));
    const best = usable.find(({ standing }) => standing.role === 'healthy') ?? usable[0];
    return {
      kind: 'add',
      use:
        best === undefined
          ? undefined
          : {
              name: nameOf(best.datasource.name),
              maker: makerOf({ keeper: { ...best.keeper, name: '', connected: false } }),
              target: best.keeper.target,
              id: best.datasource.id,
            },
    };
  }

  const health = await ask(async () => client.health());
  // The chart says that it needs a source because a read failed, and the host asks only the source that was chosen: the others may not have been read. So the first that fails is the one to say.
  const failing = held
    .map((each) => ({ ...each, standing: standingIn(health, each) }))
    .find(({ standing }) => fails(standing));
  return failing === undefined
    ? NOTHING
    : {
        kind: 'unwell',
        name: nameOf(failing.datasource.name),
        standing: failing.standing,
        target: failing.keeper.target,
        id: failing.datasource.id,
      };
}
