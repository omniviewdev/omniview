import { Activity, useEffect, useReducer, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { HostConnections } from './connections';
import type HeldView from './Held';
import type { HeldHeader } from './Held';

// A connection a person disconnected is held by the host: no window starts it until they connect it again. The pages read in it are not run meanwhile, so that none asks for it (a plugin's page may connect a stopped connection by
// itself), and the host says Disconnected and offers the person's Connect in their place (`Held.tsx`). A page that was on screen is hidden and not thrown away: what was typed in it stays.

// A chunk of its own, fetched with the first page of a connection, so that a disconnect draws its words in the same turn: a lazy component would leave the page empty for a moment.
let Held: typeof HeldView | undefined;

const NEVER = (): (() => void) => () => undefined;

export function HeldPage({ connections, plugin, connection, header, children }: {
  readonly connections: HostConnections | undefined;
  readonly plugin: string;
  /** The connection the page is read in; `undefined`: none. */
  readonly connection: string | undefined;
  /** What the header is made of where the page published none with its connection, as one that was never drawn with it. */
  readonly header: HeldHeader;
  readonly children: ReactNode;
}) {
  'use no memo'; // One read and one comparison: the compiler's cache is more of the entry bundle than it saves.
  const entry = useSyncExternalStore(connections?.store.subscribe ?? NEVER, () => connections?.store.getSnapshot().connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection));
  const held = entry?.held === true ? entry : undefined;
  // A page that was held from the start is not drawn at all.
  const [ran, setRan] = useState(false);
  if (held === undefined && !ran) {
    setRan(true);
  }

  const [, fetched] = useReducer((count: number) => count + 1, 0);
  useEffect(() => {
    if (connection !== undefined && Held === undefined) {
      import('./Held').then((module) => {
        Held = module.default;
        fetched();
      }).catch(() => undefined);
    }
  }, [connection]);
  return (
    <>
      {ran ? <Activity mode={held === undefined ? 'visible' : 'hidden'}>{children}</Activity> : null}
      {held === undefined || Held === undefined ? null : <Held entry={held} store={connections?.store} header={header} />}
    </>
  );
}
