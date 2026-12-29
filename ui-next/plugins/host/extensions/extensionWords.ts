import type { StatusRole } from '@omniviewdev/kit';
import type { ExtensionState } from '../../../shell/plugins-page/extensionTypes';
import type {
  OfferAction,
  PointKind,
  PointPlacement,
} from '../../../shell/plugins-page/extensionTypes';

// The host's words for what the extension system has: where a point puts what is offered to it, what it accepts, and the states of an extension. The Extensions page, the slot overlay and the Plugins page say them, and
// know no plugin: a plugin's own words (its name, a label) are drawn through the host's text gate where the authority makes them.

/** What a place that plugins may extend is, as a person reads it: the host's closed set of placements. */
export const PLACEMENT_WORD: Readonly<Record<PointPlacement, string>> = {
  'detail-tab': 'Detail tab',
  'overview-section': 'Overview section',
  'context-menu': 'Menu',
  sidebar: 'Sidebar view',
  'status-bar': 'Status bar item',
  'top-bar': 'Top bar item',
  'settings-editor': 'Settings editor',
  'settings-page': 'Settings page',
  'resource-tab': 'Resource tab',
  'resource-item': 'Resource menu item',
  'resource-section': 'Resource card',
  'resource-panel': 'Resource panel',
  'connection-panel': 'Connection panel',
  'list-column': 'List column',
};

/** What a point accepts: the host's closed set of kinds. */
export const KIND_WORD: Readonly<Record<PointKind, string>> = {
  section: 'Section',
  view: 'View',
  menu: 'Menu item',
  item: 'Item',
  cell: 'Column',
};

/** The state of an extension, in a word. */
export const STATE_WORD: Readonly<Record<ExtensionState, string>> = {
  active: 'Active',
  waiting: 'Waiting',
  refused: 'Refused',
  failed: 'Failed',
  off: 'Off',
  over: 'Over the limit',
};

/** The kit's role for each state, so that a state is never colour alone: well, on its way (an owner or a point that is not there yet), refused or failed, turned off by a person, or left out by a limit. */
export const STATE_ROLE: Readonly<Record<ExtensionState, StatusRole>> = {
  active: 'healthy',
  waiting: 'info',
  refused: 'error',
  failed: 'error',
  off: 'stopped',
  over: 'attention',
};

/** The states in the order a person asks about them: what is not showing, and why, before what is. */
export const STATES: readonly ExtensionState[] = [
  'failed',
  'refused',
  'waiting',
  'over',
  'off',
  'active',
];

/** The first characters of a generation token: enough to tell two loads of a plugin apart on screen. */
export const shortGeneration = (generation: string): string => generation.slice(0, 8);

/** A time in whole milliseconds, with the unit. */
export const milliseconds = (ms: number): string => `${String(ms)} ms`;

/** What a menu item does when it is chosen, as a phrase that follows its kind: the host asks first for a command that declares a confirmation, and says when that question is a destructive one. */
export function actionWord(action: OfferAction): string {
  switch (action.kind) {
    case 'info':
      return 'shows information';
    case 'openView':
      return "opens a view in the plugin's sidebar or as a tab; not offered on a page without one";
    case 'openLinked':
      return 'opens a linked resource';
    case 'command':
      return `runs a command${action.confirm === undefined ? '' : action.confirm.destructive ? ', asks first (destructive)' : ', asks first'}`;
    case 'action':
      return 'runs a backend action';
  }
}

/** What a point gives to what is added to it and what it reads, in one line: the Extensions page and the Plugins page say it the same way. */
export const factsLine = (fields: readonly string[]): string =>
  fields.length === 0 ? 'No facts' : `Facts: ${fields.join(', ')}`;

// What a place or a saved view says of a connection, which is named (`connectionName.ts`).
export const DOES_NOT_APPLY = 'Does not apply here';
export const NOT_KNOWN_YET = 'Not known yet';
export const waitingToHear = (connection: string): string =>
  `Waiting to hear what ${connection} serves`;
export const doesNotServe = (connection: string): string => `${connection} does not serve this.`;
export const couldNotRead = (connection: string): string =>
  `Couldn't read what ${connection} serves.`;

/** Said in the place of a page or a view whose plugin the window does not have. */
export const PLUGIN_OFF = 'This plugin is not installed, or is turned off.';
export const PLUGIN_FAILED = 'This plugin did not start.';
