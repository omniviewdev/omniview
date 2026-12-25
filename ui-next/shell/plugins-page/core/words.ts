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
    return `all of ${type.slice(0, -2)}`;
  }

  const kind = type.slice(type.lastIndexOf('/') + 1);
  return `${kind.charAt(0).toUpperCase()}${kind.slice(1)}`;
}

/** Every type by its word: what stands behind a count of them. */
export const typeList = (types: readonly string[]): string => types.map(typeWords).join(', ');

/** The most types a fact names one by one: more are counted, so that no list of long group names fills it. */
export const NAMED_TYPES = 3;

const typesWords = (types: readonly string[]): string => (types.length > NAMED_TYPES ? `${types.length} types` : typeList(types));

/** What a plugin borrows through another, or why an optional part of that gives nothing. `changes` says the requirement asks to update; `code` is the host's own. */
export function readsSentence(owner: string, types: readonly string[], changes: boolean, code: string | undefined): string {
  if (code === 'DEPENDENCY_CYCLE') {
    return `${owner} reads this plugin too, so it isn't started for it.`;
  }

  if (code === 'GRANT_DENIED') {
    return `${owner} doesn't share what it asks for.`;
  }

  if (code !== undefined) {
    return `${owner} isn't installed or didn't start.`;
  }

  return `Through ${owner}: ${typesWords(types)}${changes ? ', for reading and changing' : ''}`;
}

/** What a plugin lends of its connections. The host never lends a sensitive type or a write-only value. */
export function sharesSentence(types: readonly string[], changes: boolean): string {
  if (!types.includes('*')) {
    return `${typesWords(types)}, for ${changes ? 'reading and changing' : 'reading'}`;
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
