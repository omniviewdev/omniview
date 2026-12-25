import type { ActionItemV1 } from './types';

/** A name from outside the host as it is drawn: a control or bidi formatting character is its code, so that no name reorders or hides the words around it. */
export function drawnText(text: string): string {
  return text.replaceAll(/[\p{Cc}\p{Cf}]/gu, (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`);
}

/** Characters that draw nothing: a label of only these is no label. */
const NOTHING = /[\s\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}]/gu;

/** What an action is called: its label as it can be drawn, or its id where the label draws nothing. */
const actionName = ({ descriptor: { label, id } }: ActionItemV1): string => drawnText(label.replaceAll(NOTHING, '') === '' ? id : label.trim());

/** The words of a key of code: an initialism stays one word in the plural too (`URLs`, `CIDRs`), and so does a word with a version in it (`IPv4`, `W3c`, `v1beta1`). */
const WORD = /IPv\d|[A-Z]{2,}s(?![a-z])|[A-Z]+\d+[a-z]*(?:\d+[a-z]*)*|[A-Z]+(?![a-z])|[A-Z]?[a-z]+(?:\d+[a-z]*)*|\d+[a-z]*/g;
/** A word that keeps its capitals. */
const INITIALISM = /^(?:IPv\d|[A-Z][A-Z0-9]+|[A-Z]{2,}s)$/;

/**
 * A key of an action's input or output as words (`gracePeriodSeconds`: "Grace period seconds"). A key that is not one word of code (`app.example/note`, a path, a sentence) is left as it is: nothing is guessed of it.
 */
export function worded(key: string): string {
  if (!/^[A-Za-z][A-Za-z0-9]*(?:[_-][A-Za-z0-9]+)*$/.test(key)) {
    return drawnText(key);
  }

  return (key.match(WORD) ?? [key]).map((word, at) => {
    if (INITIALISM.test(word)) {
      return word;
    }

    return at === 0 ? `${word.charAt(0).toUpperCase()}${word.slice(1).toLowerCase()}` : word.toLowerCase();
  }).join(' ');
}

/** The labels of keys that stand beside each other, in their order. Where two would read alike, each is said as it is written: a person has to tell them apart. */
export function wordedKeys(keys: readonly string[]): readonly string[] {
  const labels = keys.map(worded);
  const seen = new Map<string, number>();
  for (const label of labels) {
    seen.set(label, (seen.get(label) ?? 0) + 1);
  }

  return labels.map((label, at) => ((seen.get(label) ?? 0) > 1 ? drawnText(keys[at]) : label));
}

/**
 * What an action's dialog is called: the action and what it runs on. A batch is named by how many, never by one of them. `subject` is the name the caller knows the target by; without it the
 * target's own id is said. An action on no one object (a type, a connection, a plugin) is its own name.
 */
export function actionTitle(item: ActionItemV1, targets: number, subject?: string): string {
  const action = actionName(item);
  if (targets > 1) {
    return `${action}: ${String(targets)} resources`;
  }

  const name = subject ?? item.ref.target.reference?.address.id;
  return name === undefined || name === '' ? action : `${action} ${drawnText(name)}`;
}

/** The buttons an action's dialog has of its own. The button that runs the action is never one of their names. */
const OWN_BUTTONS = new Set(['cancel', 'close', 'preview']);
/** The longest text of a button, in characters: the title of the dialog says the whole. */
const BUTTON_MAX = 40;

/** What the button that runs an action says: its verb, or the whole title where the verb alone would read as another button of the dialog. */
export function actionVerb(item: ActionItemV1, targets: number, subject?: string): string {
  const name = actionName(item);
  const title = actionTitle(item, targets, subject);
  // With no object to name it, the title is the same word again.
  const own = title === name ? `Run ${name}` : title;
  const characters = Array.from(OWN_BUTTONS.has(name.toLowerCase()) ? own : name);
  return characters.length > BUTTON_MAX ? `${characters.slice(0, BUTTON_MAX - 1).join('')}…` : characters.join('');
}
