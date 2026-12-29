// What a page below the plugin host needs of the host's pages (`plugins/host/hostPages.ts`).

/** The plugin id every host page's route carries. */
export const HOST_PLUGIN = 'host';

/** What a page says of the things behind its rail entry that only a person can end: how many, and in words (`3 need your action`), which the entry's name and tip carry. Never for work under way. */
export type RailBadge = { readonly count: number; readonly label: string };

/** Where an entry reads its badge, as `useSyncExternalStore` reads a store: the same object while the badge says the same, and `undefined` while there is nothing to say. */
export type RailBadgeSource = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => RailBadge | undefined;
};

/**
 * The page a route names when it names no page the plugin has: the plugin's own first page, whatever that is. A route is made with it where the host does not know the page yet (a link
 * to a plugin that is still loading, a plugin whose interface failed) and `complete` turns it into the plugin's `home` as soon as the plugin has one, so a tab made before that is
 * moved to the real page when the plugin loads (the model describes its tabs again when the plugins change). A character no page id has, so no page can be taken for it.
 */
export const HOME_PAGE = '$home';
