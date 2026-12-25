import { needsPerson } from './model';
import { askDataSources } from './needs/ask';
import { sharedClient } from './needs/shared';
import type { DatasourcesClient, Health, Target } from './types';

type Client = Pick<DatasourcesClient, 'health' | 'onHealth' | 'list'>;

/** The sources that the page lists as needing a person, of those that the host has heard of: a connection's own (what the connection itself reads) is none of the page's. */
async function troubled(client: Client): Promise<readonly Health[]> {
  const failing = (await client.health()).filter((health) => health.datasource !== '' && needsPerson(health, false));
  const targets = new Map(failing.map((health): [string, Target] => [JSON.stringify([health.pluginId, health.connection]), { plugin: health.pluginId, connection: health.connection }]));
  const saved = new Map(await Promise.all([...targets].map(async ([key, target]): Promise<[string, ReadonlySet<string>]> => {
    try {
      return [key, new Set((await client.list(target)).datasources.map(({ id }) => id))];
    } catch (error) {
      // A connection that lists none has none on the page.
      console.warn('[data-sources] the sources of a connection could not be listed', error);
      return [key, new Set()];
    }
  })));
  return failing.filter((health) => saved.get(JSON.stringify([health.pluginId, health.connection]))?.has(health.datasource) === true);
}

/**
 * Tells how many sources need the person, by what the host has heard of them: it reads no source. With them comes what asks the page for the first, for the
 * press that opens it. Answers what stops it.
 */
export function followNeeds(tell: (count: number, show?: () => void) => void, client: Client = sharedClient): () => void {
  let asked = 0;
  const read = () => {
    asked += 1;
    const mine = asked;
    void troubled(client).then((failing) => {
      // An answer that was overtaken says nothing of what is so now.
      if (mine !== asked) {
        return;
      }

      const [first] = failing;
      tell(failing.length, first === undefined ? undefined : () => {
        askDataSources({ kind: 'open', target: { plugin: first.pluginId, connection: first.connection }, id: first.datasource });
      });
    }, (error: unknown) => {
      console.warn('[data-sources] the health of the sources could not be read', error);
    });
  };

  const stop = client.onHealth(read);
  read();
  return () => {
    asked += 1;
    stop();
  };
}
