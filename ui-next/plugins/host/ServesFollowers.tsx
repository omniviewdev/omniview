import { Events } from '@wailsio/runtime';
import { useCallback, useEffect, useRef, useSyncExternalStore } from 'react';
import { useConnectionReadiness, type ConnectionReadiness } from '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness';
import { useResourceCatalog } from '../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Catalog } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { askShown, releaseShown } from '../../../packages/omniviewdev-runtime/src/resource/v2/shown';
import type { ExtensionAuthority } from './extensionAuthority';
import { servedOf } from './servedCatalog';
import { failuresOf, isServed, servedNeeds, setFailed, setReading, setServed } from './servedNeeds';

// What `serves` and `label` conditions ask about, and what the host reads of the resources its own points are at. The catalogs that `serves` conditions ask about: one reader for each connection that a placement needs, over the query that every screen of the window shares, so that it is read once, again when the host tells another revision
// (`presentationSignal.ts`), and never for a connection that is not open. What a connection says goes to the authority; a connection that ends, and a placement that no longer asks, takes it back.

function Follow({ authority, need, retries }: { readonly authority: ExtensionAuthority; readonly need: string; readonly retries: number }) {
  const [plugin, connection] = JSON.parse(need) as [string, string];
  const { data, isError, isFetching, refetch } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: servedOf });
  // A read that failed is passed on as such (`null`), not as one that is on its way. A catalog once read stands while its connection is silent.
  const said = data ?? (isError && !isFetching ? null : undefined);
  const read = useRef(false);
  useEffect(() => {
    const known = said !== undefined && said !== null;
    if (known || !read.current) {
      read.current = known;
      setServed(authority, need, said);
    }
  }, [authority, need, said]);
  const tried = useRef(retries);
  // What a person can ask to have read again: a read that failed, and a catalog that came without some of its types.
  const partial = isError || (data !== undefined && data.unread.length > 0);
  useEffect(() => {
    if (tried.current !== retries) {
      tried.current = retries;
      if (partial) {
        void refetch();
      }
    }
  }, [retries, partial, refetch]);
  useEffect(() => () => {
    setServed(authority, need, undefined);
  }, [authority, need]);
  return null;
}

/** A label's line: the plugin, the connection, the resource, the label and the value it is asked to have (`null`: any). */
type LabelLine = readonly [plugin: string, connection: string, resource: string, label: string, equals: string | null];

// The window's count of its asks: a release ends the ask of its number.
let asks = 0;
const revisionOf = (catalog: Catalog) => catalog.revision;

/** What was answered of one label test is taken back when no offer asks it any more: the answers of the others stay, and so does what is drawn by them. */
function Held({ authority, need }: { readonly authority: ExtensionAuthority; readonly need: string }) {
  useEffect(() => () => {
    setServed(authority, need, undefined);
  }, [authority, need]);
  return null;
}

/**
 * What is asked of one resource, in one call, which the host answers again each time it says that changed: its labels, and where the resource is wanted (`wanted`) its own reading of it. It is asked while the connection is open and no more: neither is a reason to connect. A resource is
 * asked at most 64 tests, as many as the host takes; what is past them is answered as not known. The host reads what may be said of a label from the connection's catalog, so another revision of it asks again.
 */
function FollowResource({ authority, resource, lines, wanted, retries }: { readonly authority: ExtensionAuthority; readonly resource: string; readonly lines: string; readonly wanted: boolean; readonly retries: number }) {
  const [plugin, connection, key] = JSON.parse(resource) as [string, string, string];
  // Asks again what failed, when a person asked to have it read.
  const again = useRef<() => void>(undefined);
  // `silent`: the server stopped answering, and the connection stays connected for what was read of it. It is not open to ask.
  const { phase, silent: unanswering } = useConnectionReadiness({ pluginID: plugin, connectionID: connection, enabled: true }) as ConnectionReadiness & { readonly silent?: boolean };
  const open = phase === 'connected' && !unanswering;
  // Set when the connection stops answering: until the host knows the resource again, what it does not know takes away nothing it said before. Unknown is not no.
  const silent = useRef(false);
  const { data: revision, isPending } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: revisionOf });
  useEffect(() => {
    // Asked once the window's catalog of the connection is read, or has failed: its revision is what a later ask is made for.
    if (open && isPending) {
      return undefined;
    }

    const all = lines === '' ? [] : lines.split('\n');
    if (!open) {
      // What was answered of the resource stands as it was last known.
      silent.current = true;
      return undefined;
    }

    let live = true;
    let asked = 0;
    const needs = all.slice(0, 64);
    // What is past them is answered as not known, so that nothing waits for it.
    for (const need of all.slice(64)) {
      setServed(authority, need, null);
    }

    const ask = (again = false) => {
      const turn = ++asks;
      asked = turn;
      const tests = needs.map(need => {
        const [, , , label, equals] = JSON.parse(need) as LabelLine;
        return equals === null ? { label } : { label, equals };
      });
      askShown(plugin, connection, key, turn, tests).then(({ labels: answers, resource: reading }) => {
        if (live && turn === asked) {
          needs.forEach((need, at) => {
            const answer = answers[at] === 'yes' ? true : answers[at] === 'no' ? false : null;
            if (answer !== null || !silent.current || !isServed(authority, need)) {
              setServed(authority, need, answer);
            }
          });
          // After the labels: whoever takes the reading finds them answered.
          if (wanted && (reading !== null || !silent.current)) {
            setReading(authority, resource, reading);
          }

          if (answers.every(answer => answer === 'yes' || answer === 'no') && (!wanted || reading !== null)) {
            silent.current = false;
          }
        } else if (!live) {
          releaseShown(plugin, connection, key, turn).catch(() => undefined);
        }
      }, (error: unknown) => {
        console.error('Failed to ask the labels of a resource', error);
        if (!live || turn !== asked) {
          return;
        }

        // A refused ask keeps no old answer: it is made once more, and else nothing is known. After a silence what was known stands.
        if (again && !silent.current) {
          for (const need of needs) {
            setServed(authority, need, null);
          }

          if (wanted) {
            setFailed(authority, resource);
          }
        } else if (!again) {
          ask(true);
        }
      });
    };

    again.current = () => {
      if (failuresOf(authority, resource) > 0) {
        ask();
      }
    };

    // A page of a browser is told no names, and asks of every resource it shows again.
    const stop = Events.On('resource/shown/changed', event => {
      const change = event.data;
      if (!change.pluginId || (change.pluginId === plugin && change.connectionId === connection && change.key === key)) {
        ask();
      }
    });
    ask();
    return () => {
      live = false;
      again.current = undefined;
      stop();
      releaseShown(plugin, connection, key, asked).catch(() => undefined);
    };
  }, [authority, resource, plugin, connection, key, lines, wanted, open, revision, isPending]);
  const tried = useRef(retries);
  useEffect(() => {
    if (tried.current !== retries) {
      tried.current = retries;
      again.current?.();
    }
  }, [retries]);
  // Apart from the labels: another label asked of a resource does not forget its reading for a moment.
  useEffect(() => () => {
    setReading(authority, resource, undefined);
  }, [authority, resource]);
  return lines === '' ? null : lines.split('\n').map(need => <Held key={need} authority={authority} need={need} />);
}

/** A reader for each line of `servedNeeds`, and one for each resource: nothing is read while no placement or page asks. */
export default function ServesFollowers({ authority }: { readonly authority: ExtensionAuthority }) {
  const subscribe = useCallback((notify: () => void) => authority.subscribeSlots(notify), [authority]);
  const needs = useSyncExternalStore(subscribe, () => servedNeeds(authority));
  const retries = useSyncExternalStore(subscribe, () => authority.retries());
  const catalogs: string[] = [];
  const resources = new Map<string, { readonly labels: string[]; wanted: boolean }>();
  for (const need of needs === '' ? [] : needs.split('\n')) {
    const parts = JSON.parse(need) as string[];
    if (parts.length === 2) {
      catalogs.push(need);
      continue;
    }

    const resource = JSON.stringify(parts.slice(0, 3));
    const asked = resources.get(resource) ?? { labels: [], wanted: false };
    resources.set(resource, asked);
    if (parts.length === 3) {
      asked.wanted = true;
    } else {
      asked.labels.push(need);
    }
  }

  return <>
    {catalogs.map(need => <Follow key={need} authority={authority} need={need} retries={retries} />)}
    {[...resources].map(([resource, { labels, wanted }]) => <FollowResource key={resource} authority={authority} resource={resource} lines={labels.join('\n')} wanted={wanted} retries={retries} />)}
  </>;
}
