// The native window accepts the same settings targets as the legacy shell. Keep the plugin's opaque id whole.
export const pluginPageId = (id: string): string => `plugin/${id}`;

/** The target that names one plugin's page of Settings: the address the native window takes, which the sheet reads the same way (`pageOfTarget`). The plugin's id is kept whole, whatever it holds. */
export const pluginTarget = (id: string): string =>
  `/settings?section=plugins&plugin=${encodeURIComponent(id)}`;

/** The target that names the Resource history page of Settings, which the host's own notices and pages that explain recording send a person to. */
export const HISTORY_SETTINGS_TARGET = '/settings?category=graphHistory';

/** The Agent access page, which the notice of refused connections opens. */
export const AGENT_ACCESS_SETTINGS_TARGET = '/settings?category=agentAccess';

/** The Keyboard page: the settings category `keymap`. A request for it opens in the workspace's Settings sheet, because only there are the plugins' suggested shortcuts (the live action catalogue); the window lists the same page without them. */
export const KEYMAP_PAGE_ID = 'keymap';
export const KEYMAP_SETTINGS_TARGET = `/settings?category=${KEYMAP_PAGE_ID}`;

/** The page a target names, or `undefined` when it names none. */
export function pageOfTarget(target: string): string | undefined {
  const query = target.split('#', 1)[0]?.split('?', 2)[1];
  if (query === undefined) {
    return undefined;
  }

  const params = new URLSearchParams(query);
  const plugin = params.get('section') === 'plugins';
  const id = params.get(plugin ? 'plugin' : 'category');
  if (id === null || id === '' || id.length > 256) {
    return undefined;
  }

  // The native menu's "Check for Updates…" of a host without the update dialog names `updates`, which is a group of General.
  return plugin ? pluginPageId(id) : id === 'updates' ? 'general' : id;
}
