import type { ListSourceState } from '@omniviewdev/runtime/ui/pages/v1';
import { useConnectionReadiness, useResolvedResourceTarget, useResourceTypes, type ReadTarget, type ResourceType } from '@omniviewdev/runtime/ui/v2';
import { useEffect, useRef, useState, type ReactElement } from 'react';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';
import { useReportSettled } from '../../../shell';
import { SelectionCleared } from '../pageSelection';
import { PlaceholderPage } from '../PlaceholderPage';

// The type a schema page is of, from the plugin's catalog and the target the host resolves for it, and what the page says while it has neither.

/** The type and its target, or what to say instead. A state that is `undefined` is a type the plugin's catalog does not have. */
export type SchemaTypeRead =
  | { readonly found: true; readonly type: ResourceType; readonly target: ReadTarget; /** The catalog is being read again: the one held is of the last visit. */ readonly reading: boolean }
  | { readonly found: false; readonly state: ListSourceState | undefined };

export function useSchemaType(plugin: string, connection: string | undefined, name: string): SchemaTypeRead {
  const route = { connection: connection ?? '' };
  // A connection that is not there is said, and not waited for: the catalog is read only while it is connected.
  const { phase, opening, message, connect } = useOpenedConnection(plugin, connection);
  const { resourceTypes } = useResourceTypes({ pluginID: plugin, route, enabled: connection !== undefined });
  const type = resourceTypes.data?.find((candidate) => candidate.type === name);
  // The catalog held may be from before the type was there: it is read again, once.
  const rereading = useReadAgain(`${plugin}\n${route.connection}\n${name}`, phase === 'connected' && resourceTypes.data !== undefined && type === undefined, resourceTypes.refetch);
  // The catalog's types do not say the provider they are of: the target of the type does.
  const resolved = useResolvedResourceTarget({ pluginID: plugin, route, type: name, enabled: type !== undefined });
  // Only the target the host answers for this connection as it is now claims or binds anything: none is held over a replaced connection or a resolution that failed.
  const target = resolved.data?.target;
  if (connection === undefined) {
    return { found: false, state: { kind: 'failed', message: 'No connection' } };
  }

  const failed = resourceTypes.data === undefined && resourceTypes.isError ? resourceTypes : target === undefined && resolved.isError ? resolved : undefined;
  if (failed !== undefined) {
    const again = (): void => {
      failed.refetch().catch(() => undefined);
    };

    return { found: false, state: { kind: 'failed', message: 'The type could not be read.', retry: again } };
  }

  if (resourceTypes.data !== undefined && type === undefined) {
    return { found: false, state: rereading ? { kind: 'loading' } : undefined };
  }

  if (type !== undefined && target !== undefined) {
    return { found: true, type, target, reading: resourceTypes.isFetching };
  }

  const state: ListSourceState = opening || phase === 'checking' || phase === 'connecting' || phase === 'connected'
    ? { kind: 'loading' }
    : { kind: 'failed', message: message === undefined ? 'The connection is not available.' : clipText(message, CELL_LIMITS.text), retry: () => {
      connect().catch(() => undefined);
    } };
  return { found: false, state };
}

/**
 * The connection of a page that is on screen, started if the page finds it stopped when it opens, as a plugin's page starts its own. It is asked once for each connection the page reads: one that is refused, or that stops while the page is up, waits for the
 * person. A tab that is not shown runs no effect, and so starts nothing.
 */
function useOpenedConnection(plugin: string, connection: string | undefined) {
  const readiness = useConnectionReadiness({ pluginID: plugin, connectionID: connection ?? '', enabled: connection !== undefined });
  const { phase, connect } = readiness;
  // What the connection was found to be when the page first heard of it, and whether what that asked of the page is done.
  const [found, setFound] = useState<{ readonly connection: string; readonly stopped: boolean }>();
  const [answered, setAnswered] = useState<typeof found>();
  if (connection !== undefined && phase !== 'checking' && found?.connection !== connection) {
    setFound({ connection, stopped: phase === 'disconnected' });
  }

  const asked = useRef<typeof found>(undefined);
  useEffect(() => {
    if (found?.stopped !== true || asked.current === found) {
      return;
    }

    asked.current = found;
    // A start never rejects: why it failed is what the connection says.
    connect().finally(() => {
      setAnswered(found);
    }).catch(() => undefined);
  }, [found, connect]);
  return { ...readiness, opening: phase === 'disconnected' && (found?.connection !== connection || (found?.stopped === true && answered !== found)) };
}

/** Reads again, once for each `place`, what was found not to hold the page's type, and says whether that read is still to answer. */
function useReadAgain(place: string, missing: boolean, read: () => Promise<unknown>): boolean {
  const [read_, setRead] = useState<string>();
  const asked = useRef<string>(undefined);
  useEffect(() => {
    if (!missing || asked.current === place) {
      return;
    }

    asked.current = place;
    read().finally(() => {
      setRead(place);
    }).catch(() => undefined);
  }, [place, missing, read]);
  return missing && read_ !== place;
}

/** A schema page with nothing to draw: the state the host says of it. */
export function SchemaState({ title, state }: Parameters<typeof PlaceholderPage>[0]) {
  useReportSettled(state.kind !== 'loading');
  return (
    <>
      <SelectionCleared />
      <PlaceholderPage title={clipText(title, CELL_LIMITS.word)} state={state} />
    </>
  );
}

/**
 * Holds a visit back until the catalog is not being read: a revisit holds the catalog of the last visit until the new one answers, and what the visit may read and draws is taken from what it answers. A read that fails leaves the one held.
 */
export function CatalogRead({ reading, title, children }: { readonly reading: boolean; readonly title: string; readonly children: ReactElement }) {
  const [read, setRead] = useState(!reading);
  if (!read && !reading) {
    setRead(true);
  }

  return read ? children : <SchemaState title={title} state={{ kind: 'loading' }} />;
}
