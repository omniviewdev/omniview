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
