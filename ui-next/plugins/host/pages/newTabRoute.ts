import type { Route, TabRoute } from '../../../shell/core/tabs';
import { HOST_PLUGIN } from '../../../shell/hostPages';

/** The id of the page of an empty tab among the host's pages (`NewTab.tsx`). */
export const NEW_TAB_PAGE = 'new-tab';

/** The place a new tab stands in: a connection, an app, or the window's own pages where neither is named. */
export type NewTabPlace = {
  readonly plugin?: string | undefined;
  readonly connection?: string | undefined;
};

export const newTabRoute = ({ plugin, connection }: NewTabPlace): Route => ({
  plugin: HOST_PLUGIN,
  contribution: NEW_TAB_PAGE,
  params: {
    ...(plugin === undefined ? {} : { plugin }),
    ...(connection === undefined ? {} : { connection }),
  },
});

/** The place of an empty tab, `undefined` for every other page. */
export function newTabPlace(route: TabRoute | undefined): NewTabPlace | undefined {
  if (
    route === undefined ||
    route.kind === 'extension-view' ||
    route.plugin !== HOST_PLUGIN ||
    route.contribution !== NEW_TAB_PAGE
  ) {
    return undefined;
  }

  const { plugin, connection } = route.params;
  return typeof plugin === 'string'
    ? { plugin, ...(typeof connection === 'string' ? { connection } : {}) }
    : {};
}
