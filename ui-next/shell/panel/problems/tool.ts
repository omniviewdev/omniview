import type { IconName } from '@omniviewdev/kit';
import type { ToolInput } from '../../core/panel';

// The Problems tool of the host (ch16 S114, S121; the mock's `def('problems', { title: 'Problems', icon: 'LuTriangleAlert', order: 30 })`): a singleton, with no sessions, no strip and no `+`. It lists the conditions that are
// true now (S74), and its tab carries their count (`./model.ts`, the badge).

/** The panel's id for the tool: a host tool's id has no colon (a plugin's is `<plugin>:<tool>`). */
export const PROBLEMS_TOOL_ID = 'problems';

// The glyphs of the tool are the mock's Lucide glyphs, by name: the kit's registry has them since G3 (`triangle-alert`, `circle-check`, `external-link`, and `filter-x`, which the filter of a later slice will draw).

/** The tab's glyph: the mock's `LuTriangleAlert`. */
export const PROBLEMS_ICON: IconName = 'triangle-alert';

/** The glyph of the empty state: the mock's `LuCircleCheck`. */
export const PROBLEMS_EMPTY_ICON: IconName = 'circle-check';

/** The glyph of a row's open button: the mock's `LuExternalLink`. */
export const OPEN_ICON: IconName = 'external-link';

/** What the panel registers for it: the mock's words, glyph and place (Terminal 10, Logs 20, Problems 30, Operations 40). */
export const PROBLEMS_TOOL: ToolInput = {
  id: PROBLEMS_TOOL_ID,
  label: 'Problems',
  icon: PROBLEMS_ICON,
  order: 30,
};

/** What the tool says when the list holds nothing. It claims no health: what no check reports, or not yet, is not known. */
export const PROBLEMS_EMPTY = 'No problems found';
/** Said instead where nothing is looked at: not known is never none. */
export const NOTHING_READ = 'Nothing is read';
export const connectionsRead = (read: number, total: number): string =>
  `${String(read)} of ${String(total)} connections read`;
/** What stands under the rows: the connections that are lost. */
export const connectionsLost = (lost: number): string =>
  `${String(lost)} ${lost === 1 ? 'connection' : 'connections'} not read`;

/** What it says in its place while it is not known of a connection: not known is not none. One connection is named; `waited` holds the names of those waited for, an unnamed one as `undefined`. */
export const checkingLabel = (waited: ReadonlyArray<string | undefined>): string => {
  if (waited.length > 1) {
    return `Checking ${String(waited.length)} connections`;
  }

  return waited[0] === undefined ? 'Checking' : `Checking ${waited[0]}`;
};
