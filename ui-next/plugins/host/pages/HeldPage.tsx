import { Activity, use, useCallback, useEffect, useMemo, useReducer, useState, useSyncExternalStore, type ReactNode } from 'react';
import { ConnectedContext, SignInContext } from '../../../page';
import { PageSurfaceContext, useSuspendedModals } from '../../../shell/tabs/modals';
import type { HostConnections } from '../connections';
import { CONNECTING, LOGGING_IN, loginActOf } from '../connections/words';
import { useLongStart } from './longStart';
import type HeldView from './Held';
import type { HeldHeader } from './Held';

// A connection a person disconnected is held by the host: no window starts it until they connect it again. The pages read in it are not run meanwhile, so that none asks for it (a plugin's page may connect a stopped connection by
// itself), and the host says Disconnected and offers the person's Connect in their place (`Held.tsx`). A page that was on screen is hidden and not thrown away: what was typed in it stays, also in a dialog, which is back when the page is.

// A chunk of its own, fetched with the first page of a connection, so that a disconnect draws its words in the same turn: a lazy component would leave the page empty for a moment.
let Held: typeof HeldView | undefined;

const NEVER = (): (() => void) => () => undefined;

export function HeldPage({ connections, plugin, connection, header, unstarted = false, children }: {
  readonly connections: HostConnections | undefined;
  readonly plugin: string;
  /** The connection the page is read in; `undefined`: none. */
  readonly connection: string | undefined;
  /** What the header is made of where the page published none with its connection, as one that was never drawn with it. */
  readonly header?: HeldHeader | undefined;
  /** What is in the page's place does not start the connection itself, and waits for it: a connection that is not connected is then offered as a held one is. */
  readonly unstarted?: boolean | undefined;
  readonly children: ReactNode;
}) {
  'use no memo'; // One read and one comparison: the compiler's cache is more of the entry bundle than it saves.
  const entry = useSyncExternalStore(connections?.store.subscribe ?? NEVER, () => connections?.store.getSnapshot().connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection));
  const held = entry?.held === true || unstarted ? entry : undefined;
  const store = connections?.store;
  // It stays needed while a start runs: the host can ask first, and a login takes its time.
  const [last, setLast] = useState<ReturnType<typeof loginActOf>>();
  const waits = entry?.loggingIn === true;
  const label = entry?.state === 'connecting' && !waits ? last : entry && loginActOf(entry);
  if (last !== label) {
    setLast(label);
  }

  const start = useCallback(() => {
    // A start never rejects: why it failed is what the connection then says.
    if (connection !== undefined) {
      void store?.startOver(plugin, connection);
    }
  }, [store, plugin, connection]);
  const cancel = useCallback(() => {
    if (connection !== undefined) {
      void store?.cancel(plugin, connection);
    }
  }, [store, plugin, connection]);
  const long = useLongStart(entry?.state === 'connecting' && label === undefined);
  const signIn = useMemo(() => long ? { label: 'Cancel', onSelect: cancel, title: CONNECTING.word, hint: entry?.reason } : label && { label, onSelect: start, title: waits ? LOGGING_IN.word : undefined }, [long, label, waits, start, cancel, entry?.reason]);
  useSuspendedModals(use(PageSurfaceContext), held === undefined);
  const [, fetched] = useReducer((count: number) => count + 1, 0);
  useEffect(() => {
    if (Held === undefined) {
      import('./Held').then((module) => {
        Held = module.default;
        fetched();
      }).catch(() => undefined);
    }
  }, []);
  return (
    <>
      <Activity mode={held === undefined ? 'visible' : 'hidden'}><ConnectedContext value={entry?.state === 'connected'}><SignInContext value={signIn}>{children}</SignInContext></ConnectedContext></Activity>
      {held === undefined || Held === undefined ? null : <Held entry={held} store={connections?.store} header={header} signIn={signIn} />}
    </>
  );
}
