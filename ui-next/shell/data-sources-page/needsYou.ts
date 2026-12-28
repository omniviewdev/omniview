import { needsPerson } from './model';
import { askDataSources } from './needs/ask';
import { sharedClient } from './needs/shared';
import { DELAYS, patient } from './patient';
import type { DatasourcesClient, Health, Target } from './types';

type Client = Pick<DatasourcesClient, 'health' | 'onHealth' | 'providers' | 'list'>;

/** The saved sources of each connection, as they were last listed. */
type Listed = Map<string, ReadonlySet<string>>;

const keyed = ({ pluginId, connection }: Health): string => JSON.stringify([pluginId, connection]);

/**
 * The sources that the page lists as needing a person, of those that the host has heard of: a connection's own (what the connection itself reads) is none of the page's.
 * `unsure` says that a connection could not be listed and never was: there may be more than these.
 */
async function troubled(
  client: Client,
  listed: Listed,
  delays: readonly number[],
): Promise<{ readonly failing: readonly Health[]; readonly unsure: boolean }> {
  const heard = (await client.health()).filter(
    (health) => health.datasource !== '' && needsPerson(health, false),
  );
  if (heard.length === 0) {
    return { failing: heard, unsure: false };
  }

  // The page keeps sources for the providers that serve settings alone, so what another connection reads is none of them.
  const providers = await patient(delays, async () => client.providers());
  const failing = heard.filter((health) =>
    providers.some(
      (provider) =>
        provider.pluginId === health.pluginId &&
        (provider.connections.length === 0 ||
          provider.connections.some(({ connection }) => connection === health.connection)),
    ),
  );
  const targets = new Map(
    failing.map((health): [string, Target] => [
      keyed(health),
      { plugin: health.pluginId, connection: health.connection },
    ]),
  );
  let unsure = false;
  await Promise.all(
    [...targets].map(async ([key, target]) => {
      try {
        // Every window lists at once when a health changes, and the host takes one of them.
        listed.set(
          key,
          new Set(
            (await patient(delays, async () => client.list(target))).datasources.map(
              ({ id }) => id,
            ),
          ),
        );
      } catch (error) {
        // Not listed is not none: what was listed before stands.
        unsure ||= !listed.has(key);
        console.warn('[data-sources] the sources of a connection could not be listed', error);
      }
    }),
  );
  return {
    failing: failing.filter((health) => listed.get(keyed(health))?.has(health.datasource) === true),
    unsure,
  };
}

/**
 * Tells how many sources need the person, by what the host has heard of them: it reads no source. With them comes what asks the page for the first, for the
 * press that opens it. Answers what stops it.
 */
export function followNeeds(
  tell: (count: number, show?: () => void) => void,
  client: Client = sharedClient,
  delays: readonly number[] = DELAYS,
): () => void {
  const listed: Listed = new Map();
  let asked = 0;
  const read = () => {
    asked += 1;
    const mine = asked;
    void troubled(client, listed, delays).then(
      ({ failing, unsure }) => {
        // An answer that was overtaken says nothing of what is so now. One that found none and could not look everywhere says nothing either.
        const [first] = failing;
        if (mine !== asked || (first === undefined && unsure)) {
          return;
        }

        tell(
          failing.length,
          first === undefined
            ? undefined
            : () => {
                askDataSources({
                  kind: 'open',
                  target: { plugin: first.pluginId, connection: first.connection },
                  id: first.datasource,
                });
              },
        );
      },
      (error: unknown) => {
        console.warn('[data-sources] the health of the sources could not be read', error);
      },
    );
  };

  const stop = client.onHealth(read);
  read();
  return () => {
    asked += 1;
    stop();
  };
}
