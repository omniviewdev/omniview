import { SettingsService } from '@omniviewdev/runtime/api';
import type { PickFolderResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext } from 'react';

// What a page's `settings.pickFolder` asks of the window: the native dialog in which a person adds a folder to a list setting of the page's own plugin. The host checks the setting and adds the folder (`backend/pkg/settings/pick.go`); the page
// hears what came of it and never the path. What is asked here is a guard against mistakes, as for an address outside the app (`externalOpener.ts`): a press opens one dialog, so a page that is refused a folder cannot ask again by itself.

export type FolderPickerDeps = {
  /** The host's dialog for a setting of a plugin. */
  readonly pick: (plugin: string, setting: string) => PromiseLike<string>;
  readonly userActivation: () => boolean | undefined;
  /** The number of the person's last press in this window (`presses.ts`). */
  readonly lastPress: () => number;
  /** Whether this window is the one in front. */
  readonly focused: () => boolean;
};

export type FolderPicker = (plugin: string, setting: string) => Promise<PickFolderResultV1>;

/** The one picker of a window. Null: the window has none. */
export const FolderPickerContext = createContext<FolderPicker | null>(null);

const OUTCOMES: readonly PickFolderResultV1[] = [
  'added',
  'saved',
  'there',
  'cancelled',
  'failed',
  'busy',
  'unavailable',
];

export const pickFolder: FolderPickerDeps['pick'] = async (plugin, setting) =>
  SettingsService.PickFolder(plugin, setting);

export function createFolderPicker({
  pick,
  userActivation,
  lastPress,
  focused,
}: FolderPickerDeps): FolderPicker {
  let used: number | undefined;
  let open:
    | {
        readonly plugin: string;
        readonly setting: string;
        readonly answer: Promise<PickFolderResultV1>;
      }
    | undefined;
  const ask = async (plugin: string, setting: string): Promise<PickFolderResultV1> => {
    try {
      const outcome = await pick(plugin, setting);
      return OUTCOMES.find((known) => known === outcome) ?? 'failed';
    } catch {
      return 'failed';
    }
  };

  return async (plugin, setting) => {
    // A second press while the dialog is open is for the same dialog.
    if (open !== undefined) {
      return open.plugin === plugin && open.setting === setting ? open.answer : 'busy';
    }

    const press = lastPress();
    if (userActivation() !== true || press === used || !focused() || typeof setting !== 'string') {
      console.warn(
        `[plugins] ${plugin}: pickFolder was ignored: it opens for a person's press in the window in front, once for each`,
      );
      return 'failed';
    }

    used = press;
    const answer = ask(plugin, setting);
    open = { plugin, setting, answer };
    try {
      return await answer;
    } finally {
      open = undefined;
    }
  };
}
