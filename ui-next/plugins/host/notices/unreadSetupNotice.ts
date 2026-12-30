import type { NoticesStore } from '../../../shell';
import {
  MAIN_WINDOW,
  SESSION_SLOT,
  type WindowStorageOptions,
} from '../../../shell/session/window';
import { DATA_SOURCES_ROUTE } from '../../../shell/data-sources-page';

// The notice of a setup that this version does not read. The host answers each built-in that has one a single time (`PluginManager.TakeUnreadSetups`), so what is taken is shown at once; the record keeps it, with its way to the page that
// sets it up again.

/** For each built-in with a setup of an earlier version that is not read, by its name: the file that still holds it, tokens included. */
export type UnreadSetups = Readonly<Record<string, string | undefined>>;

/** The slot the old shell kept its tabs in, and the one that says the person was told that they are not opened here. */
const EARLIER_TABS_SLOT = 'pages';
const EARLIER_TOLD_SLOT = 'earlier-told';

/** Whether the old shell's `pages` slot holds a tab the person opened: it always saved one, its own Home (`/`), where there was nothing else. */
function openedSomething(slot: string | undefined): boolean {
  if (slot === undefined) {
    return false;
  }

  const { tabs = {} } = JSON.parse(slot) as {
    readonly tabs?: Readonly<Record<string, { readonly path: string }>>;
  };
  return Object.values(tabs).some(({ path }) => path !== '/');
}

/**
 * Whether the main window holds tabs that the person opened in the old shell and nothing has been said of them: an upgrade, before this version saved a session of its own. The answer is taken: a mark is written, so it is `true` one time. Another window says
 * nothing. Never rejects: what cannot be read says nothing.
 */
export async function takeEarlierTabs({ client, name }: WindowStorageOptions): Promise<boolean> {
  try {
    const own = await name();
    if (own !== MAIN_WINDOW) {
      return false;
    }

    const slots = await client.GetState(own);
    if (
      slots[SESSION_SLOT] !== undefined ||
      slots[EARLIER_TOLD_SLOT] !== undefined ||
      !openedSomething(slots[EARLIER_TABS_SLOT])
    ) {
      return false;
    }

    await client.SaveState(own, EARLIER_TOLD_SLOT, 'true');
    return true;
  } catch (error) {
    console.warn('[notice] whether an earlier version left open tabs could not be read', error);
    return false;
  }
}

const TABS_LINE = 'Open tabs from the earlier version are not reopened';

/** What did not come over from an earlier version, in one notice: the tabs are said in the notice of a setup, and in one of their own where there is none. */
export async function tellUnreadSetups(
  take: () => Promise<UnreadSetups>,
  notices: Pick<NoticesStore, 'notify'>,
  earlierTabs?: () => Promise<boolean>,
): Promise<void> {
  let setups: UnreadSetups = {};
  try {
    setups = await take();
  } catch (error) {
    console.warn('[setup] the earlier setups were not read', error);
  }

  // `takeEarlierTabs` answers false where it cannot tell: it never rejects.
  const tabs = (await earlierTabs?.()) ?? false;
  const entries = Object.entries(setups);
  for (const [index, [name, file]] of entries.entries()) {
    notices.notify({
      title: `${name} needs to be set up again`,
      // A toast shows three lines: beside the tabs the sentence the title says already makes room for them.
      detail:
        tabs && index === 0
          ? `Open tabs did not come over. Revoke its old tokens or delete ${file}`
          : `The old setup is not read. Revoke its tokens or delete ${file}`,
      severity: 'warning',
      initiator: 'system',
      key: `unread-setup/${name}`,
      actions: [{ label: 'Data sources', primary: true, route: DATA_SOURCES_ROUTE }],
    });
  }

  if (tabs && entries.length === 0) {
    notices.notify({
      title: TABS_LINE,
      detail: 'Open the pages you need again.',
      severity: 'info',
      initiator: 'system',
      key: 'earlier-tabs',
    });
  }
}
