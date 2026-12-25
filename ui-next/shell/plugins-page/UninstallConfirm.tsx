import { ConfirmUninstall } from './ConfirmUninstall';
import { uninstallWords } from './core/uninstallWords';
import { useKeptFiles, type KeptSource } from './keptSource';

// The Uninstall confirm of one plugin: the words say what the host does, with the folders a recovery kept for it, which the uninstall deletes too.

export type UninstallConfirmProps = {
  readonly id: string;
  readonly plugin: { readonly name: string; readonly version: string; readonly devMode: boolean };
  /** The plugin's open tabs in this window. */
  readonly tabs: number;
  readonly kept: KeptSource | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

export default function UninstallConfirm({ id, plugin, tabs, kept, onConfirm, onCancel }: UninstallConfirmProps) {
  const read = useKeptFiles(kept);
  const files = read?.find((entry) => entry.pluginID === id);
  // What the uninstall under way set aside stays, so it is not named among what is deleted.
  const folders = read === undefined ? null : (files?.folders ?? []).filter((folder) => files?.stays?.includes(folder) !== true);
  return <ConfirmUninstall words={uninstallWords(plugin.name, plugin.devMode, tabs, folders)} version={plugin.version} onConfirm={onConfirm} onCancel={onCancel} />;
}
