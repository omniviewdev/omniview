// The paths of view files that the schema of their type does not have, of the plugins that are being written: found when the page of an object is opened, said on the plugin's page of the Plugins page. It holds names of the author's own files and nothing of an object.

import { addListener } from '../../listen';

export type ViewPathNote = {
  readonly plugin: string;
  readonly type: string;
  readonly paths: readonly string[];
};

let held: readonly ViewPathNote[] = [];
const listeners = new Set<() => void>();

/** What was found for one type of a plugin, in place of what was found before; no path takes the note away. */
export function noteViewPaths(plugin: string, type: string, paths: readonly string[]): void {
  const before = held.find((note) => note.plugin === plugin && note.type === type);
  if (
    before === undefined
      ? paths.length === 0
      : before.paths.length === paths.length && before.paths.every((path, at) => path === paths[at])
  ) {
    return;
  }

  held = [
    ...held.filter((note) => note !== before),
    ...(paths.length === 0 ? [] : [{ plugin, type, paths }]),
  ];
  for (const listener of listeners) {
    listener();
  }
}

export const viewPathNotes = (): readonly ViewPathNote[] => held;

export function onViewPathNotes(listener: () => void): () => void {
  return addListener(listeners, listener);
}
