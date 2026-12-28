import { drawnText } from '../../../consent/words';
import type { ActionItemV1 } from './types';

/** Characters that draw nothing: a label of only these is no label. */
const NOTHING = /[\s\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}]/gu;

/** What an action is called: its label as it can be drawn, or its id where the label draws nothing. */
const actionName = ({ descriptor: { label, id } }: ActionItemV1): string =>
  drawnText(label.replaceAll(NOTHING, '') === '' ? id : label.trim());

/** "5 zones"; a word that is not one plain word is said as it is named. */
export function counted(word: string, count: number): string {
  if (!/^[a-z]+$/i.test(word)) {
    return `${drawnText(word)}: ${String(count)}`;
  }

  const plural = /(?:s|x|ch|sh)$/.test(word)
    ? `${word}es`
    : /[^aeiou]y$/.test(word)
      ? `${word.slice(0, -1)}ies`
      : `${word}s`;
  return `${String(count)} ${plural}`;
}

/**
 * What an action's dialog is called: the action and what it runs on. A batch is named by how many, never by one of them. `subject` is the name the caller knows the target by; without it the
 * target's own id is said. An action on no one object (a type, a connection, a plugin) is its own name. One that takes chosen objects is often a verb and what it sets ("Set limits"), so a colon
 * keeps it apart from the name, and several of one kind are named by it (`kind`).
 */
export function actionTitle(
  item: ActionItemV1,
  targets: number,
  subject?: string,
  kind?: string,
): string {
  const action = actionName(item);
  if (targets > 1) {
    return `${action}: ${counted(kind ?? 'resource', targets)}`;
  }

  const name = subject ?? item.ref.target.reference?.address.id;
  if (name === undefined || name === '') {
    return action;
  }

  return `${action}${item.descriptor.accepts === undefined ? '' : ':'} ${drawnText(name)}`;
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
  return characters.length > BUTTON_MAX
    ? `${characters.slice(0, BUTTON_MAX - 1).join('')}…`
    : characters.join('');
}
