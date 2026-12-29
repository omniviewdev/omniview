import { isCancelledError, parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { IconName, TabsItem } from '@omniviewdev/kit';
import {
  createCentre,
  createNoticesAnnouncer,
  createNoticesStore,
  type Contributions,
  type LoadedNotices,
  type NoticesBindings,
  type NoticesStore,
  type Route,
  type TabsStore,
} from '../../../shell';
import { activePageIn } from '../../../shell/core/context';
import { line } from '../../../shell/core/notices/text';
import type { TabRoute } from '../../../shell/core/tabs';
import { routeKey } from '../context/contributions';
import { type PluginSource } from '../../loader/pluginSource';
import type { PluginEntry } from '../../loader/pluginStore';
import { DEFAULT_RAIL_ICON, railOf } from '../../../shell/pluginRail';
import type { ExtensionAuthority } from '../extensions/extensionAuthority';
import { createHostValue, type HostValue } from '../../../shell/settings/hostValue';
import type { HostCategory, SettingsClient } from '../../../shell/settings/model/types';

// The host's side of the notices (ui-next/shell/core/notices is the model, ui-next/shell/notices draws its toasts): the store with the host's seam behind it, the one real source that feeds it, and what keeps it true
// while the window lives. The model is plugin-agnostic and so is this: which plugins exist and what a route can do come from what the host already answers (the plugin source, the tab model's contributions), and the
// host's own words are the only ones written here.
//
// THE SOURCE is a failed action of a page (`pageFailures.ts`): a command of a page's header fails with what the runtime's hooks throw, the host's `apperror` envelope as a `RuntimeError` whose message is its JSON.
// The runtime's `parseAppError` is the one parser (decision R13); the model maps what it answers (`noticeFromHostError`): the title is the class's, the detail the plugin's one sentence, FORBIDDEN, UNAUTHORIZED, INTERNAL
// and PROVIDER_ERROR keep the host's own text, raw text is never chrome, and a cancellation is no notice. The toast offers Retry, which asks the same command again. NOT a source: the command palette, whose
// feedback is its own status line (S85: never a toast for palette feedback); it only holds the stack back while it is open (S89a).

/** What tells the notices that a modal owns the window (ch16 S89a): the command palette is the one today. */
export type ModalSource = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly open: () => boolean;
};

export type HostNoticesDeps = {
  readonly reportError?: (() => void) | undefined;
  /** The tab model: a notice's route opens through it, and the tab on screen is what an Open never opens again. */
  readonly tabs: TabsStore;
  /** The installed plugins and the state each is in. */
  readonly plugins: PluginSource;
  /** The window's extension authority: it names a contributor that has no entry among the plugins (a route-less one). Absent: the window has none. */
  readonly authority?: Pick<ExtensionAuthority, 'sourceName'> | null | undefined;
  /** What the tab model asks the host: whether a route can open. */
  readonly contributions: Contributions;
  readonly platform: 'mac' | 'other';
  /** The history the window saved (`loadNotices`): it is where the model starts, and it is saved from the moment the window is on screen. Absent: no history comes back and none is saved. */
  readonly saved?: LoadedNotices | undefined;
  /** How long a toast that closes by itself stays, in milliseconds: the person's notification duration. It is followed from `attach` until the function it answers is called. Absent: the model's own eight seconds. */
  readonly toastDuration?: HostValue<number> | undefined;
};

/** The default, and the bounds, of the notification duration in seconds (`internal/settings/notifications.go`). */
const TOAST_SECONDS = Object.freeze({ fallback: 8, min: 2, max: 60 });

/** What the host's `notifications` category says of the toast duration, in milliseconds: a whole number of seconds inside the host's bounds, else the default. */
export function toastMsOf(category: HostCategory | undefined): number {
  const entry = category?.settings.toastDuration;
  const held = entry?.value ?? entry?.default;
  const seconds =
    typeof held === 'number' &&
    Number.isInteger(held) &&
    held >= TOAST_SECONDS.min &&
    held <= TOAST_SECONDS.max
      ? held
      : TOAST_SECONDS.fallback;
  return seconds * 1000;
}

/** The notification duration of the app: the host's settings service, loaded with the first `attach` (the settings client is the sheet's lazy chunk). */
export function appToastDuration(
  load: () => Promise<SettingsClient> = async () =>
    import('../../../shell/settings/runtime').then(({ runtimeClient }) => runtimeClient()),
): HostValue<number> {
  return createHostValue({ category: 'notifications', read: toastMsOf, client: load });
}

/** What the shell is given (`NoticesBindings`), and what the host starts once the window is on screen. */
export type HostNotices = NoticesBindings & {
  /**
   * Keeps the model in step with the window: the stack waits while a modal is open, a plugin that left takes the code of its notices with it and every action is asked again what it can do when the plugins or the
   * tab on screen change. Answers the function that undoes all of it. It costs nothing while nothing happens: three subscriptions and no timer.
   */
  readonly attach: (modal: ModalSource) => () => void;
};

/**
 * A command of `plugin`'s page failed with `error`: the failure is that plugin's notice. A Retry, when supplied, asks by the same path.
 * What the runtime's parser makes of the error is all that is read of it: a cancellation is no notice, and what is not the host's envelope is a generic failure that shows none of its text.
 */
export function failureNotice(
  store: NoticesStore,
  plugin: string,
  error: unknown,
  retry?: () => void,
  group?: string,
): void {
  if (!isCancelledError(error)) {
    console.error(`[notices] a command of ${plugin} failed`, error);
  }

  store
    .forSource(plugin)
    .fromError(parseAppError(error), {
      group,
      actions:
        retry === undefined
          ? undefined
          : [{ id: 'again', label: 'Retry', icon: 'rotate-cw', primary: true, run: retry }],
    });
}

/** The route of the tab on screen, as a destination: the same object until the tab moves, and none for a view an extension mounted, which is never offered as a destination. */
function destinationOf(route: TabRoute | undefined): Route | undefined {
  return route?.kind === 'extension-view' ? undefined : route;
}

/** What a plugin is called: its contribution's name once it is ready, else the name its manifest gives it. */
export function nameOf(entries: readonly PluginEntry[], id: string): string | undefined {
  const entry = entries.find((candidate) => candidate.id === id);
  return entry === undefined
    ? undefined
    : entry.phase === 'ready'
      ? entry.contribution.plugin.name
      : entry.name;
}

/**
 * What a plugin is called wherever the host says a contributor's name (a menu item's metadata, a notice's source, a sentence about a failure): its contribution's name once it is ready, else the name its manifest gives it, else the name the window's extension sources give a plugin with no
 * entry (a route-less contributor), else its ID.
 */
export function contributorName(
  entries: readonly PluginEntry[],
  authority: Pick<ExtensionAuthority, 'sourceName'> | null | undefined,
  id: string,
): string {
  return nameOf(entries, id) ?? authority?.sourceName(id) ?? id;
}

/** The most of a plugin's name said beside what it added to a page of another. */
const SIGNATURE_LIMIT = 80;

/** Whose a card or a tab is: the inventory's name of the plugin and not the one its code gives itself, so that nothing of one signs itself as another. */
export function contributorSignature(
  entries: readonly PluginEntry[],
  authority: Pick<ExtensionAuthority, 'sourceName'>,
  id: string,
): string {
  return line(
    entries.find((entry) => entry.id === id)?.name ?? authority.sourceName(id) ?? id,
    SIGNATURE_LIMIT,
  );
}

/** What a card or a panel says after its title: whose it is, and nothing where the title is that name already. */
export const besides = (title: string, by: string): string | undefined =>
  title.toLowerCase() === by.toLowerCase() ? undefined : by;

/** What a contributor's own tab is marked with: what the rail draws for a plugin it lists, else what the manifest declares (a plugin with no page). */
export function contributorMark(
  entries: readonly PluginEntry[],
  authority: Pick<ExtensionAuthority, 'sourceMark'>,
  id: string,
): NonNullable<TabsItem['mark']> {
  const listed = railOf(entries).find((entry) => entry.id === id);
  if (listed !== undefined) {
    return {
      icon: listed.icon,
      tone: listed.accent ?? 'neutral',
      image: listed.image,
      brand: listed.brand,
    };
  }

  const declared = authority.sourceMark(id);
  return {
    icon: declared?.glyph ?? DEFAULT_RAIL_ICON,
    image: declared?.image,
    brand: declared?.brand,
  };
}

/** The mark of a contributor that has a picture of its own (an image, or its brand's), in a place that draws `glyph` for one that has none. */
export function ownMark(
  authority: Pick<ExtensionAuthority, 'sourceMark'>,
  id: string,
  glyph: IconName,
): NonNullable<TabsItem['mark']> | undefined {
  const { image, brand } = authority.sourceMark(id) ?? {};
  return image === undefined && brand === undefined ? undefined : { icon: glyph, image, brand };
}

export function createHostNotices(deps: HostNoticesDeps): HostNotices {
  const { tabs, plugins, contributions, platform, saved, authority, toastDuration } = deps;
  const announcer = createNoticesAnnouncer();
  // The notification centre: the bell and the summary toast's Show share it (the store's `openCenter` is its `open`).
  const centre = createCentre();
  const store = createNoticesStore({
    initial: saved?.initial,
    openCenter: centre.open,
    open: (destination, options) => tabs.open(destination, options),
    availability: contributions.availability,
    current: (route) => {
      const on = destinationOf(activePageIn(tabs)?.location.route);
      return on !== undefined && routeKey(on) === routeKey(route);
    },
    announce: announcer.announce,
    pluginName: (plugin) => contributorName(plugins.getSnapshot(), authority, plugin),
    platform,
    toastMs: toastDuration?.get,
  });

  const attach = (modal: ModalSource): (() => void) => {
    const ready = (): Set<string> =>
      new Set(
        plugins.getSnapshot().flatMap((entry) => (entry.phase === 'ready' ? [entry.id] : [])),
      );
    let known = ready();
    let shown = destinationOf(activePageIn(tabs)?.location.route);
    let held = false;

    const syncModal = (): void => {
      const open = modal.open();
      if (open !== held) {
        held = open;
        store.hold('modal', open);
      }
    };

    syncModal();
    // A modal owns the window (S89a; the browser's own modal would close a popover): the centre closes when the palette opens.
    const stopModal = modal.subscribe(() => {
      if (modal.open()) {
        centre.close();
      }
    });
    const stopSaving = saved?.attach(store);
    const stopDuration = toastDuration?.start();
    const stops = [
      modal.subscribe(syncModal),
      stopModal,
      // A plugin that is not ready any more (reloaded, failed, gone) has left: the code of its notices is gone with it, and every notice asks again what its actions can do.
      plugins.subscribe(() => {
        const now = ready();
        for (const id of known) {
          if (!now.has(id)) {
            store.removePlugin(id);
          }
        }

        known = now;
        store.refresh();
      }),
      // A route is not opened when it is the page the user is on (OF3): the model asks again when the tab on screen moves.
      tabs.subscribe(() => {
        const route = destinationOf(activePageIn(tabs)?.location.route);
        if (route !== shown) {
          shown = route;
          store.refresh();
        }
      }),
    ];
    return () => {
      for (const stop of stops) {
        stop();
      }

      // The history is written once more before the window goes, and the saver is let go of.
      stopSaving?.();
      stopDuration?.();

      if (held) {
        held = false;
        store.hold('modal', false);
      }
    };
  };

  const { reportError } = deps;
  return {
    store,
    announcer,
    attach,
    centre:
      reportError === undefined
        ? centre
        : {
            ...centre,
            reportError: () => {
              centre.close();
              reportError();
            },
          },
  };
}
