/** What the Agent access page says of a change the host did not make: the person's own no needs no reason. A module of its own, so that the window's first code, which reads the policy for its notice, does not carry it. */
export function failureText(failed: string, error: unknown): string {
  const message = error instanceof Error ? error.message : String(error);
  return message.endsWith('settings approval denied') ? 'Not changed.' : `${failed}: ${message}`;
}
