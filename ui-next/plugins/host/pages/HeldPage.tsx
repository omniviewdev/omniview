import {
  Activity,
  use,
  useCallback,
  useEffect,
  useMemo,
  useReducer,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import { ConnectedContext, SignInContext } from '../../../page';
import { PageSurfaceContext, useSuspendedModals } from '../../../shell/tabs/modals';
import type { HostConnections } from '../../../shell/connections/contracts';
import { CONNECTING, LOGGING_IN, loginActOf } from '../../../shell/connections/words';
import { useLongStart } from './longStart';
import type HeldView from './Held';
import type { HeldHeader } from './Held';

// A connection a person disconnected is held by the host: no window starts it until they connect it again. The pages read in it are not run meanwhile, so that none asks for it (a plugin's page may connect a stopped connection by
// itself), and the host says Disconnected and offers the person's Connect in their place (`Held.tsx`). A page that was on screen is hidden and not thrown away: what was typed in it stays, also in a dialog, which is back when the page is.

// A chunk of its own, fetched with the first page of a connection, so that a disconnect draws its words in the same turn: a lazy component would leave the page empty for a moment.
let Held: typeof HeldView | undefined;

const NEVER = (): (() => void) => () => undefined;

const NEVER_RESOLVED = new Promise<never>(() => undefined);

/** Holds what is in it as it was last drawn: while it is `off` nothing in it runs, also not where React draws what is hidden. Only for the inside of a hidden `Activity`, which takes the suspension. */
function Unrun({ off, children }: { readonly off: boolean; readonly children: ReactNode }) {
  if (off) {
    use(NEVER_RESOLVED);
  }

  return <>{children}</>;
}

export function HeldPage({
  connections,
  plugin,
  connection,
  header,
  unstarted = false,
  instead,
  children,
}: {
  readonly connections: HostConnections | undefined;
  readonly plugin: string;
  /** The connection the page is read in; `undefined`: none. */
  readonly connection: string | undefined;
  /** What the header is made of where the page published none with its connection, as one that was never drawn with it. */
  readonly header?: HeldHeader | undefined;
  /** What is in the page's place does not start the connection itself, and waits for it: a connection that is not connected is then offered as a held one is. */
  readonly unstarted?: boolean | undefined;
  /** What the host draws in the page's place where there is no connection to read it in. The page is hidden and nothing of it runs, so that no plugin is asked for a connection that is gone; it is back as it was when `instead` goes. */
  readonly instead?: ReactNode;
  readonly children: ReactNode;
}) {
  'use no memo'; // One read and one comparison: the compiler's cache is more of the entry bundle than it saves.
  const entry = useSyncExternalStore(connections?.store.subscribe ?? NEVER, () =>
    connections?.store
      .getSnapshot()
      .connections.find((candidate) => candidate.plugin === plugin && candidate.key === connection),
  );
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
  const signIn = useMemo(
    () =>
      long
        ? { label: 'Cancel', onSelect: cancel, title: CONNECTING.word, hint: entry?.reason }
        : label && { label, onSelect: start, title: waits ? LOGGING_IN.word : undefined },
    [long, label, waits, start, cancel, entry?.reason],
  );
  const away = instead !== undefined;
  useSuspendedModals(use(PageSurfaceContext), held === undefined && !away);
  const [, fetched] = useReducer((count: number) => count + 1, 0);
  useEffect(() => {
    if (Held === undefined) {
      import('./Held')
        .then((module) => {
          Held = module.default;
          fetched();
        })
        .catch(() => undefined);
    }
  }, []);
  return (
    <>
      <Activity mode={held === undefined && !away ? 'visible' : 'hidden'}>
        <Unrun off={away}>
          <ConnectedContext value={entry?.state === 'connected'}>
            <SignInContext value={signIn}>{children}</SignInContext>
          </ConnectedContext>
        </Unrun>
      </Activity>
      {instead}
      {held === undefined || Held === undefined ? null : (
        <Held entry={held} store={connections?.store} header={header} signIn={signIn} />
      )}
    </>
  );
}
