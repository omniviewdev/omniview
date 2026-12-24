/** Whether the host's refusal says that the change is in force and could not be saved. */
export function isNotSaved(error: unknown): boolean {
  return (error instanceof Error ? error.message : String(error)).includes('is in force, but it could not be saved');
}

/** What the Agent access page says of a change the host did not make: the person's own no needs no reason. A module of its own, so that the window's first code, which reads the policy for its notice, does not carry it. */
export function failureText(failed: string, error: unknown, refused = 'Not changed.'): string {
  const message = error instanceof Error ? error.message : String(error);
  if (message.endsWith('settings approval denied')) {
    return refused;
  }

  if (message.includes('settings changed while awaiting approval')) {
    return 'Not changed: the settings changed while you were asked. Try again.';
  }

  return isNotSaved(error) ? 'In force, but not saved: a restart would undo it.' : `${failed}: ${message}`;
}
