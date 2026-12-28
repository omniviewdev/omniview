import { languages } from 'monaco-editor/esm/vs/editor/editor.api.js';

/** A name as the YAML service writes it, and what it puts after it: a default, an only choice, or the names that must stand inside. */
const NAMED =
  /^((?:- )?(?:"(?:[^"\\]|\\.)*"|'(?:[^']|'')*'|(?:[^\n:]|:(?=\S))+):)(?:[ \t]*(\r?\n[ \t]*))?/u;

/** What takes the place of a row that a person chose, without a value that nobody chose. A group stays open for the first name inside it. No row is left of one that stands for a whole group, `object`: it writes the names that must be there with their defaults, and each of them has a row of its own. */
export function nameOnly(item: languages.CompletionItem): languages.CompletionItem | undefined {
  if (item.kind === languages.CompletionItemKind.Class) {
    return undefined;
  }

  if (item.kind === languages.CompletionItemKind.Module && item.insertText.startsWith('- ')) {
    return { ...item, insertText: '- ' };
  }

  if (item.kind !== languages.CompletionItemKind.Property) {
    return item;
  }

  const [, name, inside] = NAMED.exec(item.insertText) ?? [];
  return name === undefined ? item : { ...item, insertText: name + (inside ?? ' ') };
}
