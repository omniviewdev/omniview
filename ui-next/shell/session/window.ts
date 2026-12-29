import type { SessionStorage } from './types';

// The session kept in the slots of the window the host's Go side holds for it (`backend/window`: `GetState` returns a window's slots, `SaveState` stores one and persists them to `windows.json` in
// the instance's state root, atomically, and flushes at shutdown). One window, one set of slots, one state root for each channel: the isolation the feature channel already has. The old shell keeps
// its `pages` and `drawer` there; the session uses its own slots and reads no other. The runtime's binding and the window's name are handed in, so this knows no runtime.

/** The slot of a window that holds its session. */
export const SESSION_SLOT = 'session';
/** The slot of what the window had told of the moves of its connections (`plugins/host/connections/seenMoves.ts`). */
export const MOVES_SLOT = 'moves';

/** The slot of the main window that holds what was told of updates (`shell/whats-new/seen.ts`, `SeenSlot`). */
export const NEWS_SLOT = 'whats-new';

/**
 * That slot, for any window: `holder` is the name the host takes for the main window (a page of a browser has its own name, and the host keeps it for the main window). `client` asks the host every
 * time: a record is read again before it is written, so the one snapshot of the slots that a window restores from would answer with what was there at the start.
 */
export function newsSlot(client: WindowState, holder: () => Promise<string>) {
  return {
    read: async () => (await client.GetState(await holder()))[NEWS_SLOT],
    write: async (text: string) => client.SaveState(await holder(), NEWS_SLOT, text),
  };
}

/** The slot that a window opened by an explicit action carries beside its session, until the window has read it once: its tabs were handed to it, not restored from an earlier run. */
export const SUPPLIED_SLOT = 'supplied';

/** What the session needs of the host's window service: the two calls, as the generated binding has them. */
export type WindowState = {
  readonly GetState: (name: string) => Promise<Readonly<Record<string, string | undefined>>>;
  readonly SaveState: (name: string, slot: string, stateJSON: string) => Promise<void>;
};

export type WindowStorageOptions = {
  readonly client: WindowState;
  /** The name of the window this page is in (the runtime knows it). Asked for once, and again after a failure. */
  readonly name: () => Promise<string>;
};

export function windowStorage({ client, name }: WindowStorageOptions): SessionStorage {
  let named: Promise<string> | undefined;
  const windowName = async (): Promise<string> => {
    named ??= name().catch((error: unknown) => {
      named = undefined;
      throw error;
    });
    return named;
  };

  return {
    read: async () => (await client.GetState(await windowName()))[SESSION_SLOT],
    write: async (text) => {
      await client.SaveState(await windowName(), SESSION_SLOT, text);
    },
    // A slot is JSON in the host, and what is kept aside may not be (it is kept because it could not be read): it goes in as a JSON string, and comes out of it exactly as it was.
    keep: async (aside, text) => {
      await client.SaveState(await windowName(), aside, JSON.stringify(text));
    },
  };
}

/**
 * Whether the session of this window was handed to it by the action that opened it (a tab moved or torn off into a new window), and not restored from an earlier run. The mark is taken: it is
 * cleared as it is read, so that the next start of the window restores its tabs as any other. Never rejects: a mark that cannot be read is no mark, so the person's choice about restoring decides.
 */
export async function takeSuppliedSession({
  client,
  name,
}: WindowStorageOptions): Promise<boolean> {
  try {
    const own = await name();
    if ((await client.GetState(own))[SUPPLIED_SLOT] !== 'true') {
      return false;
    }

    await client.SaveState(own, SUPPLIED_SLOT, 'false');
    return true;
  } catch (error) {
    console.warn('[session] whether this window was opened with its tabs could not be read', error);
    return false;
  }
}

/** Whether the interface before 0.37.0 ran in this window: it saved its own two slots, and no session. Never rejects. */
export async function ranOldInterface({ client, name }: WindowStorageOptions): Promise<boolean> {
  try {
    const slots = await client.GetState(await name());
    return slots.pages !== undefined || slots.drawer !== undefined;
  } catch {
    return false;
  }
}

/** The window the host's service keeps for a page served to a browser (and the only one a development instance has): `window.MainWindowName` in `backend/window`. */
export const MAIN_WINDOW = 'main';

export type WindowNameOptions = {
  /** The name the runtime gives the window this page is in. */
  readonly name: () => Promise<string>;
  /** The windows the host's window service knows (`List`). */
  readonly list: () => Promise<ReadonlyArray<{ readonly name: string }>>;
};

/**
 * The window this page is in, as the host's window service knows it. The app's own windows are registered with the service, so the runtime's name is the service's. A page the host serves to a
 * browser (server mode: development, the seam check) is no native window: the host names it for the connection (`browser-4`), the service has no such window, and the page keeps its session in
 * the main window's slots (every such tab of one instance shares them, as they share the instance). Rejects when either call does.
 */
export async function resolveWindowName({ name, list }: WindowNameOptions): Promise<string> {
  const own = await name();
  const known = await list();
  return known.some((candidate) => candidate.name === own) ? own : MAIN_WINDOW;
}

/** The longest a page waits to be known as a window before it mounts all the same: longer than a slow events socket takes, short enough that a page whose socket never opens is not left blank. */
export const HOST_KNOWS_WITHIN_MS = 6_000;

/**
 * Settles once the host knows this page as a window, which every call that depends on the window needs. A native window is one from the start. A page of a browser is one only once its
 * events socket is registered: until then the host refuses its calls, or answers them as the first native window's, and lists no window for it. So while the list is empty the page waits
 * for the socket's next opening (`nextOpening`, asked for before the list so that an opening in between is not missed) and asks again. A host that cannot be asked, or does not know the
 * page within `within`, is not waited for: the page mounts and says what it finds.
 */
export async function hostKnowsPage(
  list: WindowNameOptions['list'],
  nextOpening: () => Promise<unknown>,
  within: number = HOST_KNOWS_WITHIN_MS,
): Promise<void> {
  const known = async (): Promise<void> => {
    const opening = nextOpening();
    if ((await list()).length === 0) {
      await opening;
      await known();
    }
  };

  let timer: ReturnType<typeof setTimeout> | undefined;
  const over = new Promise<void>((done) => {
    timer = setTimeout(done, within);
  });
  await Promise.race([known().catch(() => undefined), over]);
  clearTimeout(timer);
}
