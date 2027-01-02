// The words the Plugins page says that are the host's own, in the house voice (a full sentence with contractions, ch16 X3). The state sentences of a plugin that stopped, did not start or timed out are NOT here: they are
// the window's (`ui-next/plugins/loader/failure.ts`, the same ones the rail's tip and a failed tab say), so one failure is worded one way on every surface.

/** What the page says of the capabilities a plugin's process reports and its manifest does not declare. `names` are the host's own capability names, never a plugin's text. */
export function undeclaredCapabilitiesSentence(names: readonly string[]): string {
  return `This plugin reports capabilities its manifest does not declare: ${names.join(', ')}. They are not active.`;
}

/** What the page says of the capabilities a plugin declares and serves, and this host serves nothing for: the log contracts that signals replaced, for one. */
export function unservedCapabilitiesSentence(names: readonly string[]): string {
  return `This plugin provides capabilities this version of Omniview does not use: ${names.join(', ')}. They are not active.`;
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
export type TypePair = {
  readonly operation: string;
  readonly type: string;
  /** Of a group: the owner offers some of it. */ readonly partly?: boolean | undefined;
};

/** A word of a type, cut in its middle to what a row holds: the group it begins with and the kind it ends with both stay. */
const cut = (word: string): string =>
  word.length <= 80 ? word : `${word.slice(0, 39)}…${word.slice(-40)}`;

/** The group of a type pattern, which tells apart two types of one word. */
function groupOf(pattern: string): string {
  const type = pattern.slice(pattern.indexOf(':') + 1);
  const group = type.slice(0, Math.max(type.lastIndexOf('/'), 0));
  return group === '' ? 'core' : group;
}

/** The types among the pairs that share their word with another of them: those say their group, wherever they stand. */
function alike(pairs: readonly TypePair[]): ReadonlySet<string> {
  const byWord = new Map<string, Set<string>>();
  for (const { type } of pairs) {
    const word = typesWords([type]);
    byWord.set(word, (byWord.get(word) ?? new Set()).add(type));
  }

  return new Set(
    [...byWord.values()].filter((types) => types.size > 1).flatMap((types) => [...types]),
  );
}

/** Each type once, by its own name and not by its word, which two types may share: those of `told` say their group. */
function wordsOfTypes(pairs: readonly TypePair[], told: ReadonlySet<string>): readonly string[] {
  return [
    ...new Map(
      pairs.map((pair) => [`${String(pair.partly === true)} ${pair.type}`, pair]),
    ).values(),
  ].map(({ type, partly }) => {
    const word =
      partly === true ? typesWords([type]).replace(/^all of /, 'part of ') : typesWords([type]);
    if (!told.has(type)) {
      return cut(word);
    }

    // Where the group does not tell them apart either, only the whole pattern does.
    const group = groupOf(type);
    const twin = [...told].some(
      (other) =>
        other !== type && typesWords([other]) === typesWords([type]) && groupOf(other) === group,
    );
    return cut(`${word} (${twin ? type : group})`);
  });
}

/** How many types that are read one sentence names; the rest are counted. A type that is changed is always named. */
const NAMED = 12;

function listed(pairs: readonly TypePair[], told: ReadonlySet<string>, named = NAMED): string {
  const unique = wordsOfTypes(pairs, told);
  const more = unique.length - named;
  return more > 0
    ? `${unique.slice(0, named).join(', ')} and ${String(more)} more`
    : unique.join(', ');
}

const changes = ({ operation }: TypePair): boolean => operation === 'update';

/** Pairs in few words: what is read and what is changed, each list of its own pairs alone. `update` changes; every other operation reads. */
export function pairsWords(pairs: readonly TypePair[], told = alike(pairs)): string {
  const read = listed(
    pairs.filter((pair) => !changes(pair)),
    told,
  );
  const change = listed(pairs.filter(changes), told, Infinity);
  return [read === '' ? '' : `Read ${read}.`, change === '' ? '' : `Change ${change}.`]
    .filter((part) => part !== '')
    .join(' ');
}

/** The ways of reading a type, by what each does, in the order they are said. */
const READING = [
  ['catalog', 'describe'],
  ['get', 'open'],
  ['enumerate', 'list'],
] as const;

/**
 * What the owner doesn't offer of what is asked, so that nothing that is said to be given is said to be missing too: of a group that is offered in part, not all of it, which is said of the changing where only that is in part; of a
 * type that is read, only the ways of reading it that are missing; and every other pair as it is asked.
 */
function unofferedSentence(
  owner: string,
  given: readonly TypePair[],
  missing: readonly TypePair[],
  told: ReadonlySet<string>,
): string {
  const read = new Set(given.filter((pair) => !changes(pair)).map(({ type }) => type));
  const inPart = missing
    .filter(({ partly }) => partly === true)
    .map(({ operation, type }) => ({ operation, type }));
  const readInPart = inPart.filter((pair) => !changes(pair));
  const changedInPart = inPart.filter(
    (pair) => changes(pair) && !readInPart.some(({ type }) => type === pair.type),
  );
  const whole = missing.filter(({ partly }) => partly !== true);
  const ways = whole.filter((pair) => !changes(pair) && read.has(pair.type));
  const byWays = new Map<string, TypePair[]>();
  for (const type of new Set(ways.map((pair) => pair.type))) {
    const of = ways.filter((pair) => pair.type === type);
    const said = READING.filter(([operation]) =>
      of.some((pair) => pair.operation === operation),
    ).map(([, word]) => word);
    const words =
      said.length > 1 ? `${said.slice(0, -1).join(', ')} or ${String(said.at(-1))}` : said.join('');
    byWays.set(words, [...(byWays.get(words) ?? []), ...of]);
  }

  const none = whole.filter((pair) => !ways.includes(pair));
  // The pairs as they are asked make sentences of their own; what is only a part of a type is one more.
  const pairs = none.length === 0 ? '' : pairsWords(none, told);
  // The types of a clause that says itself how much of them is meant go without their own "all of".
  const bare = (of: readonly TypePair[], named?: number): string =>
    listed(of, told, named).replace(/(^|, )all of /g, '$1');
  const rest = [
    readInPart.length === 0 ? '' : `all of ${bare(readInPart, Infinity)}`,
    changedInPart.length === 0 ? '' : `to change all of ${bare(changedInPart, Infinity)}`,
    ...[...byWays].map(([words, of]) => `to ${words} ${bare(of)}`),
  ]
    .filter((part) => part !== '')
    .join(', or ');
  return [
    pairs === '' ? '' : `${owner} doesn't offer: ${pairs}`,
    rest === '' ? '' : `${pairs === '' ? owner : 'It also'} doesn't offer ${rest}.`,
  ]
    .filter((sentence) => sentence !== '')
    .join(' ');
}

/** What a plugin borrows through another, or why that gives less than it asks. `given` is what the host says the grant gives; `refused` is the host's own: its code, and the asked pairs that the owner does not offer. */
export function readsSentence(
  owner: string,
  given: readonly TypePair[],
  refused: { readonly code: string; readonly missing: readonly TypePair[] } | undefined,
): string {
  const code = refused?.code;
  const missing = refused?.missing ?? [];
  const told = alike([...given, ...missing]);
  const unoffered = unofferedSentence(owner, given, missing, told);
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

  return [given.length === 0 ? '' : `Through ${owner}: ${pairsWords(given, told)}`, unoffered]
    .filter((part) => part !== '')
    .join(' ');
}

/** Words for some of the lent types, told apart as a borrower's are: a type whose word another of them has says its group. */
function lentWords(types: readonly string[]): (of: readonly string[]) => string {
  const pairsOf = (of: readonly string[]): readonly TypePair[] =>
    of.map((type) => ({ operation: '', type }));
  const told = alike(pairsOf(types));
  return (of) => wordsOfTypes(pairsOf(of), told).join(', ');
}

/** What a plugin lends of its connections. The host never lends a sensitive type or a write-only value. */
export function sharesSentence(types: readonly string[], changeable: readonly string[]): string {
  const words = lentWords(types);
  // More than three are counted, so that no list of long group names fills the fact; the card names them in its tooltip.
  const few = (of: readonly string[]): string =>
    of.length > COUNTED ? `${String(of.length)} types` : words(of);
  // An export of every type never lends changing them: only what is named beside it can be changed.
  const named = changeable.filter((type) => type !== '*');
  const too = named.length > 0 ? `; ${few(named)} can be changed too` : '';
  if (types.includes('*')) {
    return `Every type that is not sensitive, for reading${too}`;
  }

  if (named.length === types.length) {
    return `${few(types)}, for reading and changing`;
  }

  return `${few(types)}, for reading${named.length > COUNTED ? `; ${String(named.length)} can be changed too` : too}`;
}

/** The names behind a sentence of [sharesSentence] that counts, for its tooltip: nothing where the sentence names them all. */
export function sharesNames(
  types: readonly string[],
  changeable: readonly string[],
): string | undefined {
  const named = changeable.filter((type) => type !== '*');
  const every = types.includes('*');
  if (every ? named.length <= COUNTED : types.length <= COUNTED) {
    return undefined;
  }

  const words = lentWords(types);
  const list = (of: readonly string[]): string =>
    of.length > TOLD
      ? `${words(of.slice(0, TOLD))} and ${String(of.length - TOLD)} more`
      : words(of);
  if (every) {
    return `Can be changed: ${list(named)}`;
  }

  // What can be changed is named apart where it is not all of them.
  return named.length === 0 || named.length === types.length
    ? list(types)
    : `${list(types)}. Can be changed: ${list(named)}`;
}

/** How many types a sentence of what is lent names, and how many its tooltip does. */
const COUNTED = 3;
const TOLD = 40;

/** What the header's chip says of a plugin that runs: the list says nothing of one (its row has no chip), so the state has no word of its own. */
export const RUNNING = 'Running';

/** What a plugin that is in one of these states is told, under its headline. */
export const SENTENCES = {
  running: '',
  starting: 'The plugin is starting. The page opens when it is ready.',
  recovering:
    'The host is starting the plugin again after it stopped. The page opens when it is ready.',
  stopping: "The plugin is stopping, so its pages can't open.",
  degraded: 'The plugin is running, but some of its calls fail. Some pages may not work.',
  disabled: 'Enable it to open its pages.',
  stopped: 'Start it to open its pages.',
  removing: 'The plugin is being removed.',
  unknown: 'The host reports a state that this version of the app does not know.',
  build: "The development build failed, so the plugin can't start.",
} as const;
