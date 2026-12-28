/** The fields of `navigator` that the rule below reads. */
export type RunChordScope = {
  readonly userAgent?: string | undefined;
  readonly maxTouchPoints?: number | undefined;
};

/**
 * The chord that runs what is written in a `CodeEditor` that is given an `onRun`, as a person reads it on a control: `⌘↵` where the editor binds Command and Enter, `Ctrl+Enter` where it binds Control and Enter.
 *
 * The editor binds `KeyMod.CtrlCmd | KeyCode.Enter`, which its engine resolves by its own rule: a Mac is a user agent that names `Macintosh`, and so is a touch device whose user agent names Macintosh, iPad or iPhone. This applies the same rule,
 * so that the text on a control and the key the editor answers to are one decision; a host never works out the platform of the editor for itself.
 */
export function runChord(
  scope: RunChordScope | undefined = typeof navigator === 'undefined' ? undefined : navigator,
): string {
  const agent = scope?.userAgent ?? '';
  const touch = (scope?.maxTouchPoints ?? 0) > 0;
  const mac =
    agent.includes('Macintosh') || (touch && (agent.includes('iPad') || agent.includes('iPhone')));
  return mac ? '⌘↵' : 'Ctrl+Enter';
}
