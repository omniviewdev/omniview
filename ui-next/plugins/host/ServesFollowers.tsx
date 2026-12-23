import { Events } from '@wailsio/runtime';
import { useCallback, useEffect, useSyncExternalStore } from 'react';
import { useConnectionReadiness } from '../../../packages/omniviewdev-runtime/src/hooks/connection/useConnectionReadiness';
import { useResourceCatalog } from '../../../packages/omniviewdev-runtime/src/hooks/resource/useResourceCatalog';
import type { Catalog } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { LabelAnswers, LabelRelease } from '../../../packages/omniviewdev-runtime/src/resource/v2/labels';
import type { ExtensionAuthority } from './extensionAuthority';
import { servedNeeds, setServed } from './servedNeeds';

// What `serves` and `label` conditions ask about. The catalogs that `serves` conditions ask about: one reader for each connection that a placement needs, over the query that every screen of the window shares, so that it is read once, again when the host tells another revision
// (`presentationSignal.ts`), and never for a connection that is not open. What a connection says goes to the authority; a connection that ends, and a placement that no longer asks, takes it back.

const served = (catalog: Catalog) => ({ provider: catalog.provider, types: catalog.types.map(type => type.type), unread: catalog.unread ?? [] });

function Follow({ authority, need }: { readonly authority: ExtensionAuthority; readonly need: string }) {
  const [plugin, connection] = JSON.parse(need) as [string, string];
  const { data } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: served });
  useEffect(() => {
    setServed(authority, need, data);
  }, [authority, need, data]);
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

/**
 * The labels asked of one resource, in one call, which the host answers again each time it says they changed. It is asked while the connection is open and no more: a label is never a reason to connect. A resource is asked at most 64
 * tests, as many as the host takes; what is past them stays not known. The host reads what may be said of a label from the connection's catalog, so another revision of it asks again.
 */
function FollowLabels({ authority, resource, lines }: { readonly authority: ExtensionAuthority; readonly resource: string; readonly lines: string }) {
  const [plugin, connection, key] = JSON.parse(resource) as [string, string, string];
  const { phase } = useConnectionReadiness({ pluginID: plugin, connectionID: connection, enabled: true });
  const open = phase === 'connected';
  const { data: revision } = useResourceCatalog({ pluginID: plugin, route: { connection }, enabled: true, refresh: 'whenStale', select: revisionOf });
  useEffect(() => {
    if (!open) {
      // What was answered of a connection that has ended is not known of it any more.
      for (const need of lines.split('\n')) {
        setServed(authority, need, undefined);
      }

      return undefined;
    }

    let live = true;
    let asked = 0;
    const needs = lines.split('\n').slice(0, 64);
    const ask = (again = false) => {
      const turn = ++asks;
      asked = turn;
      const tests = needs.map(need => {
        const [, , , label, equals] = JSON.parse(need) as LabelLine;
        return equals === null ? { label } : { label, equals };
      });
      LabelAnswers(plugin, connection, key, turn, tests).then(answers => {
        if (live && turn === asked) {
          needs.forEach((need, at) => {
            setServed(authority, need, answers[at] === 'yes' ? true : answers[at] === 'no' ? false : null);
          });
        } else if (!live) {
          LabelRelease(plugin, connection, key, turn).catch(() => undefined);
        }
      }, (error: unknown) => {
        console.error('Failed to ask the labels of a resource', error);
        if (!live || turn !== asked) {
          return;
        }

        // A refused ask keeps no old answer: it is made once more, and else nothing is known.
        if (again) {
          for (const need of needs) {
            setServed(authority, need, null);
          }
        } else {
          ask(true);
        }
      });
    };

    // A page of a browser is told no names, and asks of every resource it shows again.
    const stop = Events.On('resource/labels/changed', event => {
      const change = event.data;
      if (!change.pluginId || (change.pluginId === plugin && change.connectionId === connection && change.key === key)) {
        ask();
      }
    });
    ask();
    return () => {
      live = false;
      stop();
      LabelRelease(plugin, connection, key, asked).catch(() => undefined);
    };
  }, [authority, plugin, connection, key, lines, open, revision]);
  useEffect(() => () => {
    for (const need of lines.split('\n')) {
      setServed(authority, need, undefined);
    }
  }, [authority, lines]);
  return null;
}

/** A reader for each line of `servedNeeds`, and one for the labels of each resource: nothing is read while no placement or page asks. */
export default function ServesFollowers({ authority }: { readonly authority: ExtensionAuthority }) {
  const needs = useSyncExternalStore(useCallback((notify: () => void) => authority.subscribeSlots(notify), [authority]), () => servedNeeds(authority));
  const catalogs: string[] = [];
  const labelled = new Map<string, string[]>();
  for (const need of needs === '' ? [] : needs.split('\n')) {
    const parts = JSON.parse(need) as string[];
    if (parts.length === 2) {
      catalogs.push(need);
    } else {
      const resource = JSON.stringify(parts.slice(0, 3));
      labelled.set(resource, [...labelled.get(resource) ?? [], need]);
    }
  }

  return <>
    {catalogs.map(need => <Follow key={need} authority={authority} need={need} />)}
    {[...labelled].map(([resource, lines]) => <FollowLabels key={resource} authority={authority} resource={resource} lines={lines.join('\n')} />)}
  </>;
}
