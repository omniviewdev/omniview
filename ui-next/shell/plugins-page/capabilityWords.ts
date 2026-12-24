// These words describe declared plugin features, never runtime grants or restrictions.

const WORDS: Readonly<Record<string, string>> = {
  ui: 'Pages',
  resource: 'Resources',
  exec: 'Shell access',
  networker: 'Port forwarding',
  log: 'Logs',
  metric: 'Metrics',
  signals: 'Metrics, logs and events',
  settings: 'Settings',
  agent: 'Agent guidance',
};

/** The word for one kind. A kind this version does not know is shown as its own text, capitalised, so a newer host's kind is said and never dropped. */
export function capabilityWord(kind: string): string {
  return Object.hasOwn(WORDS, kind) ? (WORDS[kind] ?? kind) : `${kind.charAt(0).toUpperCase()}${kind.slice(1)}`;
}
