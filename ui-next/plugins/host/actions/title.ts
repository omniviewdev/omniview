import type { ActionItemV1 } from './types';

/** A name from outside the host as it is drawn: a control or bidi formatting character is its code, so that no name reorders or hides the words around it. */
export function drawnText(text: string): string {
  return text.replaceAll(/[\p{Cc}\p{Cf}]/gu, (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`);
}

/** Characters that draw nothing: a label of only these is no label. */
const NOTHING = /[\s\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}]/gu;

/** What an action is called: its label as it can be drawn, or its id where the label draws nothing. */
const actionName = ({ descriptor: { label, id } }: ActionItemV1): string => drawnText(label.replaceAll(NOTHING, '') === '' ? id : label.trim());

/**
 * A key of an action's input or output as words (`gracePeriodSeconds`: "Grace period seconds"). A key that is not one word of code (`app.example/note`, a path, a sentence) is left as it is: nothing is guessed of it.
 */
export function worded(key: string): string {
  if (!/^[A-Za-z][A-Za-z0-9]*(?:[_-][A-Za-z0-9]+)*$/.test(key)) {
    return drawnText(key);
  }

  const words = key.replaceAll(/[_-]+/g, ' ').replaceAll(/([a-z0-9])([A-Z])/g, '$1 $2').replaceAll(/([A-Z]+)([A-Z][a-z])/g, '$1 $2').split(' ');
  // An initialism keeps its capitals.
  return words.map((word, at) => {
    if (/^[A-Z][A-Z0-9]+$/.test(word)) {
      return word;
    }

    return at === 0 ? `${word.charAt(0).toUpperCase()}${word.slice(1).toLowerCase()}` : word.toLowerCase();
  }).join(' ');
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
