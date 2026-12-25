import type { ActionItemV1 } from './types';

/** A name from outside the host as it is drawn: a control or bidi formatting character is its code, so that no name reorders or hides the words around it. */
export function drawnText(text: string): string {
  return text.replaceAll(/[\p{Cc}\p{Cf}]/gu, (character) => `⟦U+${character.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')}⟧`);
}

/**
 * What an action's dialog is called: the action and what it runs on. A batch is named by how many, never by one of them. `subject` is the name the caller knows the target by; without it the
 * target's own id is said. An action on no one object (a type, a connection, a plugin) is its own name.
 */
export function actionTitle({ descriptor, ref }: ActionItemV1, targets: number, subject?: string): string {
  const action = descriptor.label || descriptor.id;
  if (targets > 1) {
    return `${action}: ${String(targets)} resources`;
  }

  const name = subject ?? ref.target.reference?.address.id;
  return name === undefined || name === '' ? action : `${action} ${drawnText(name)}`;
}
