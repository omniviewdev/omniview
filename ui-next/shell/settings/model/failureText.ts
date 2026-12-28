const messageOf = (error: unknown): string =>
  error instanceof Error ? error.message : String(error);
const denied = (message: string): boolean => message.endsWith('settings approval denied');
const withdrawn = (message: string): boolean =>
  message.includes('settings changed while awaiting approval');

/** Whether the host's refusal says that the change is in force and could not be saved. */
export function isNotSaved(error: unknown): boolean {
  return messageOf(error).includes('is in force, but it could not be saved');
}

/** What the Agent access page says of a change the host did not make: the person's own no needs no reason. A module of its own, so that the window's first code, which reads the policy for its notice, does not carry it. */
/** Whether the host's question ended with no answer of yes: the person's no, or a question withdrawn. Nothing failed. */
export function isRefused(error: unknown): boolean {
  const message = messageOf(error);
  return denied(message) || withdrawn(message);
}

export function failureText(failed: string, error: unknown, refused = 'Not changed.'): string {
  const message = messageOf(error);
  if (denied(message)) {
    return refused;
  }

  if (withdrawn(message)) {
    return 'Settings changed, try again';
  }

  // The host's error is a sentence without its end, as every error there is.
  if (message === 'the question could not be shown') {
    return `${failed}: ${message}.`;
  }

  return isNotSaved(error)
    ? 'In force, but not saved: a restart would undo it.'
    : `${failed}: ${message}`;
}
