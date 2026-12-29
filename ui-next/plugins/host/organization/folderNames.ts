import { clip } from '../../../shell';
import type { HomeFolder } from '../home/Home';

const NAME = 48;

/** A name as the host compares two (`folderName` in `backend/pkg/organization/folder.go`): without the joiners that nobody sees, composed, and with its case folded, which is upper case and back for every letter but the dotless i, with one small sigma wherever a word ends. The host has the last word. */
export const folded = (name: string): string =>
  name
    .replaceAll(/[\u200C\u200D]/g, '')
    .trim()
    .normalize('NFC')
    .split('ı')
    .map((part) => part.toLowerCase().toUpperCase().toLowerCase())
    .join('ı')
    .replaceAll('ς', 'σ')
    .normalize('NFC');

/** The folder of the host's of exactly this name: the one that stands where a new one would (`isTaken`), else the only one that stands in another. */
export function folderNamed(
  folders: readonly HomeFolder[],
  name: string,
): { readonly folder: HomeFolder | undefined; readonly isTaken: boolean } {
  const same = folders.filter(
    (folder) => folder.keeper === undefined && folded(folder.name) === folded(name),
  );
  const top = same.find(({ parent }) => parent === undefined);
  return { folder: top ?? (same.length === 1 ? same[0] : undefined), isTaken: top !== undefined };
}

/** What stands beside a name that an app has for a folder of its own. */
export function alsoKept(folders: readonly HomeFolder[], name: string): string | undefined {
  const same = folders.find(
    (folder) => folder.keeper !== undefined && folded(folder.name) === folded(name),
  );
  return same?.keeper === undefined
    ? undefined
    : `${same.keeper.name} has a folder "${clip(same.name, NAME)}" too. They stay apart for now.`;
}

export const takenWords = (name: string): string =>
  `There is already a folder "${clip(name, NAME)}".`;
