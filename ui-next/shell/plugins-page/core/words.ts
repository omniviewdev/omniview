// The words the Plugins page says that are the host's own, in the house voice (a full sentence with contractions, ch16 X3). The state sentences of a plugin that stopped, did not start or timed out are NOT here: they are
// the window's (`ui-next/plugins/loader/failure.ts`, the same ones the rail's tip and a failed tab say), so one failure is worded one way on every surface.

/** What the page says of the capabilities a plugin's process reports and its manifest does not declare. `names` are the host's own capability names, never a plugin's text. */
export function undeclaredCapabilitiesSentence(names: readonly string[]): string {
  return `This plugin reports capabilities its manifest does not declare: ${names.join(', ')}. They are not active.`;
}

/** A type pattern of a manifest as a person reads it, without the selector's prefix: `acme:acme.example/gadgets` is `Gadgets`, and `acme.example/*` all of a group. */
function typeWords(pattern: string): string {
  const type = pattern.slice(pattern.indexOf(':') + 1);
  if (type.endsWith('/*')) {
    const group = type.slice(0, -2);
    return `all of ${group === '' ? 'the core group' : group}`;
  }

  const kind = type.slice(type.lastIndexOf('/') + 1);
  return `${kind.charAt(0).toUpperCase()}${kind.slice(1)}`;
}

export const typesWords = (types: readonly string[]): string => types.map(typeWords).join(', ');

/** One operation that a manifest asks on a type pattern. */
export type TypePair = { readonly operation: string; readonly type: string; /** Of a group: the owner offers some of it. */ readonly partly?: boolean | undefined };

/** A word of a type, cut in its middle to what a row holds: the group it begins with and the kind it ends with both stay. */
const cut = (word: string): string => (word.length <= 80 ? word : `${word.slice(0, 39)}…${word.slice(-40)}`);

/** The group of a type pattern, which tells apart two types of one word. */
function groupOf(pattern: string): string {
  const type = pattern.slice(pattern.indexOf(':') + 1);
  const group = type.slice(0, Math.max(type.lastIndexOf('/'), 0));
  return group === '' ? 'core' : group;
}

/** Each type once, by its own name and not by its word, which two types may share: those say their group. */
function wordsOfTypes(pairs: readonly TypePair[]): readonly string[] {
  const types = [...new Map(pairs.map((pair) => [`${String(pair.partly === true)} ${pair.type}`, pair])).values()].map(({ type, partly }) => {
    const word = typesWords([type]);
    return { type, word: partly === true ? word.replace(/^all of /, 'part of ') : word };
  });
  const uses = new Map<string, number>();
  for (const { word } of types) {
    uses.set(word, (uses.get(word) ?? 0) + 1);
  }

  return types.map(({ type, word }) => cut((uses.get(word) ?? 0) > 1 ? `${word} (${groupOf(type)})` : word));
}

/** How many types that are read one sentence names; the rest are counted. A type that is changed is always named. */
const NAMED = 12;

function listed(pairs: readonly TypePair[], named = NAMED): string {
  const unique = wordsOfTypes(pairs);
  const more = unique.length - named;
  return more > 0 ? `${unique.slice(0, named).join(', ')} and ${String(more)} more` : unique.join(', ');
}

/** Pairs in few words: what is read and what is changed, each list of its own pairs alone. `update` changes; every other operation reads. */
export function pairsWords(pairs: readonly TypePair[]): string {
  const read = listed(pairs.filter(({ operation }) => operation !== 'update'));
  const change = listed(pairs.filter(({ operation }) => operation === 'update'), Infinity);
  return [read === '' ? '' : `Read ${read}.`, change === '' ? '' : `Change ${change}.`].filter((part) => part !== '').join(' ');
}

/** What a plugin borrows through another, or why that gives less than it asks. `given` is what the host says the grant gives; `refused` is the host's own: its code, and the asked pairs that the owner does not offer. */
export function readsSentence(owner: string, given: readonly TypePair[], refused: { readonly code: string; readonly missing: readonly TypePair[] } | undefined): string {
  const code = refused?.code;
  const missing = refused?.missing ?? [];
  const unoffered = missing.length === 0 ? '' : `${owner} doesn't offer: ${pairsWords(missing)}`;
  if (code === 'DEPENDENCY_CYCLE') {
    return `${owner} reads this plugin too, so it isn't started for it.`;
  }

  if (code === 'GRANT_DENIED') {
    return unoffered === '' ? `${owner} doesn't share what it asks for.` : unoffered;
  }

  // No pair and no reason is an owner that is not there: nothing is said to be read through it, and it is still named.
  if (code === undefined ? given.length === 0 : code !== 'NOT_OFFERED') {
    return `${owner} isn't installed or didn't start.`;
  }

  return [given.length === 0 ? '' : `Through ${owner}: ${pairsWords(given)}`, unoffered].filter((part) => part !== '').join(' ');
}

/** What a plugin lends of its connections. The host never lends a sensitive type or a write-only value. */
export function sharesSentence(types: readonly string[], changes: boolean): string {
  if (!types.includes('*')) {
    // More than three are counted, so that no list of long group names fills the fact; the card names them in its tooltip.
    return `${types.length > 3 ? `${types.length} types` : typesWords(types)}, for ${changes ? 'reading and changing' : 'reading'}`;
  }

  // An export of every type never lends changing them: only what is named beside it can be changed.
  const named = types.filter((type) => type !== '*');
  const too = changes && named.length > 0 ? `; ${typesWords(named)} can be changed too` : '';
  return `Every type that is not sensitive, for reading${too}`;
}

/** What the header's chip says of a plugin that runs: the list says nothing of one (its row has no chip), so the state has no word of its own. */
export const RUNNING = 'Running';

/** What a plugin that is in one of these states is told, under its headline. */
export const SENTENCES = {
  running: '',
  starting: 'The plugin is starting. The page opens when it is ready.',
  recovering: 'The host is starting the plugin again after it stopped. The page opens when it is ready.',
  stopping: 'The plugin is stopping, so its pages can\'t open.',
  degraded: 'The plugin is running, but some of its calls fail. Some pages may not work.',
  disabled: 'Enable it to open its pages.',
  stopped: 'Start it to open its pages.',
  removing: 'The plugin is being removed.',
  unknown: 'The host reports a state that this version of the app does not know.',
  build: 'The development build failed, so the plugin can\'t start.',
} as const;
