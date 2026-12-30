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
  credential: 'Credentials',
  visuals: 'Resource icons',
};

/** The word for one kind, without its contract's version (`log.v2`). A kind this version does not know is shown as its own text, capitalised, so a newer host's kind is said and never dropped. */
export function capabilityWord(declared: string): string {
  const kind = declared.replace(/\.v\d+$/, '');
  return Object.hasOwn(WORDS, kind)
    ? (WORDS[kind] ?? kind)
    : `${kind.charAt(0).toUpperCase()}${kind.slice(1)}`;
}

/** The words of a plugin's kinds, each once: one that provides signals provides metrics, logs and events. */
export const capabilityList = (kinds: readonly string[]): string =>
  [
    ...new Set(
      kinds
        .flatMap((kind) => (kind === 'signals' ? ['metric', 'log', 'events'] : [kind]))
        .map(capabilityWord),
    ),
  ].join(', ');
