import { useEffect, useState } from 'react';
import { isNativeWindow } from '../core/native';
import type { TabRoute } from '../core/tabs';
import { elsewhere as otherWindows } from './elsewhere';
import { ConfirmUninstall } from './ConfirmUninstall';
import { uninstallWords } from './core/uninstallWords';
import { useKeptFiles, type KeptSource } from './keptSource';

// The Uninstall confirm of one plugin: the words say what the host does, with the folders a recovery kept for it, which the uninstall deletes too.

export type UninstallConfirmProps = {
  readonly id: string;
  readonly plugin: { readonly name: string; readonly version: string; readonly devMode: boolean };
  /** The plugin's open tabs in this window. */
  readonly tabs: number;
  /** The routes of the tabs of the other windows. */
  readonly elsewhere: (() => Promise<readonly TabRoute[]>) | undefined;
  readonly kept: KeptSource | undefined;
  /** What the end of the plugin ends beside its actions, in the host's words, empty where that is nothing. */
  readonly ends: ((id: string) => Promise<string>) | undefined;
  readonly onConfirm: () => void;
  readonly onCancel: () => void;
};

/** How many tabs of the plugin the other windows hold: none where they cannot be asked. */
function useTabsElsewhere(id: string, elsewhere: UninstallConfirmProps['elsewhere']): number {
  const [count, setCount] = useState(0);
  useEffect(() => {
    let gone = false;
    (elsewhere ?? (isNativeWindow() ? otherWindows : undefined))?.()
      .then((routes) => {
        if (!gone) {
          setCount(routes.filter((route) => route.plugin === id).length);
        }
      })
      .catch(() => undefined);
    return () => {
      gone = true;
    };
  }, [id, elsewhere]);
  return count;
}

/** What ends with the plugin: nothing until the host answers, `null` where it could not. */
function useEnds(id: string, read: UninstallConfirmProps['ends']): string | null {
  const [ends, setEnds] = useState<string | null>('');
  useEffect(() => {
    let gone = false;
    const say = (words: string | null) => {
      if (!gone) {
        setEnds(words);
      }
    };

    read?.(id).then(say, () => {
      say(null);
    });
    return () => {
      gone = true;
    };
  }, [id, read]);
  return ends;
}

export default function UninstallConfirm({
  id,
  plugin,
  tabs,
  elsewhere,
  kept,
  ends: readEnds,
  onConfirm,
  onCancel,
}: UninstallConfirmProps) {
  const others = useTabsElsewhere(id, elsewhere);
  const read = useKeptFiles(kept);
  const ends = useEnds(id, readEnds);
  const files = read?.find((entry) => entry.pluginID === id);
  // What the uninstall under way set aside stays, so it is not named among what is deleted.
  const folders =
    read === undefined
      ? null
      : (files?.folders ?? []).filter((folder) => files?.stays?.includes(folder) !== true);
  return (
    <ConfirmUninstall
      words={uninstallWords(plugin.name, plugin.devMode, tabs + others, folders, ends)}
      version={plugin.version}
      onConfirm={onConfirm}
      onCancel={onCancel}
    />
  );
}
