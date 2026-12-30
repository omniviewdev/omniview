// Why a plugin has no contribution, as the page words it. Seven kinds, each a different thing for a person to do:
//
// - `missing`:      the bundle could not be read (not installed, removed, the host could not serve it). Try again, or reinstall.
// - `incompatible`: the bundle imports what this version of the app does not serve, so it was built for another one. Update the plugin.
// - `broken`:       the bundle was read and did not start: it threw when it ran, or its dependency list could not be read, so it never ran. A defect of the plugin.
// - `timeout`:      it did not finish in time.
// - `contract`:     it ran but does not hand the host a contribution this version understands (`admit.ts`).
// - `development`:  a plugin linked to its source tree whose dev server could not give its page: not ready, no page to serve, or a build that failed. The words are the dev server's own (Vite's): the one text of a plugin
//                   that a window shows, because the person who runs a dev server is the author of what it says.
// - `unloaded`:     it had a contribution, and the host says it stopped serving the window or could not start (`plugin/unloaded`, loader/lifecycle.ts): its process crashed, it is reloading, its load failed, its process
//                   did not answer in time, or the host refused it because it speaks a plugin protocol this Omniview does not run (`incompatible`). Wait, or try again, except for the last: asking again cannot help.
//
// The messages are sentences for the page; the detail is for the log and the details view. A failure is a value, never a throw, past the loader.

import { errorMessage } from '../../shell/core/values';

export type LoadFailureKind =
  | 'missing'
  | 'incompatible'
  | 'broken'
  | 'timeout'
  | 'contract'
  | 'development'
  | 'unloaded';

/**
 * Why the host says a plugin is not serving the window: what the event carries besides the plugin's id (backend/pkg/plugin/events.go, `UnloadCause`). One of seven words, never text: each is worded here, for the person, by the host.
 * `failed` and `timeout` are the end of a load that went wrong (its files did not validate, its process did not start, or it did not answer within the loader's own start timeout), told by the host whether the load was a reload, a retry or a first load.
 * `incompatible` is the host's refusal of a plugin whose process speaks a plugin protocol this Omniview does not run, decided from the number the handshake negotiated; it brings the two numbers (`Incompatibility`).
 */
export type UnloadCause =
  | 'crashed'
  | 'reloaded'
  | 'uninstalled'
  | 'disabled'
  | 'failed'
  | 'timeout'
  | 'incompatible';

export const UNLOAD_CAUSES: readonly UnloadCause[] = [
  'crashed',
  'reloaded',
  'uninstalled',
  'disabled',
  'failed',
  'timeout',
  'incompatible',
];

/** A closed range of plugin protocol numbers (`ProtocolRange`, backend/pkg/plugin/types/protocol.go). */
export type ProtocolRange = { readonly oldest: number; readonly newest: number };

/**
 * Why the host refused a plugin by protocol number, as the numbers the host decided on and nothing else (`Incompatibility`, backend/pkg/plugin/types/protocol.go): the protocol the plugin's process negotiated and the range this
 * Omniview runs. It rides the event (`plugin/unloaded`) and the plugin's inventory entry (`PluginInfo.incompatible`); no word of the plugin's or of go-plugin's travels with it, and the words are this file's.
 */
export type Incompatibility = {
  readonly pluginProtocol: number;
  readonly accepted: ProtocolRange;
  /** Refused for what it answered or reported over the protocol, which the numbers do not say. */
  readonly wire?: true | undefined;
  /** The id of the plugin this one reads through, where that one needs an update. */
  readonly waitsFor?: string | undefined;
  /** The oldest Omniview that runs the plugin, or the one it waits for, where this one is older (`HostVersion`). The protocol numbers then say nothing. */
  readonly minOmniview?: HostVersion | undefined;
  /** Refused for its `contract.json`, or waiting for one that was: the numbers then say nothing. */
  readonly contract?: true | undefined;
  /** Which way it does not fit, where the inventory entry says (`PluginInfo.unfit`); the event does not carry it. */
  readonly unfit?: Unfit | undefined;
};

export type Fit = 'too-new' | 'too-old' | 'missing';
export type Lack = {
  readonly surface: string;
  readonly item?: string | undefined;
  readonly needs?: number | undefined;
  readonly has?: number | undefined;
};
export type Unfit = { readonly fit: Fit; readonly lacks: readonly Lack[]; readonly more: number };

/** What follows a plugin's name, as the host words it (`contract.Fit.Words`). */
export const FIT_WORDS: Readonly<Record<Fit, string>> = {
  'too-new': 'needs a newer Omniview',
  'too-old': 'is for an older Omniview',
  missing: 'uses something this Omniview does not have',
};

/** The host keeps five (`maxLacks`); a name is the plugin's build's and is cut and kept on one line. */
const MAX_LACKS = 5;
const MAX_LACK_NAME = 128;

const lackName = (value: unknown): string =>
  typeof value === 'string'
    ? value.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, '').slice(0, MAX_LACK_NAME)
    : '';
const count = (value: unknown): number | undefined =>
  typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined;

export function readUnfit(value: unknown): Unfit | undefined {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  const fit: unknown = Reflect.get(value, 'fit');
  if (fit !== 'too-new' && fit !== 'too-old' && fit !== 'missing') {
    return undefined;
  }

  const listed: unknown = Reflect.get(value, 'lacks');
  const lacks = (Array.isArray(listed) ? listed : [])
    .slice(0, MAX_LACKS)
    .flatMap((entry: unknown): Lack[] => {
      if (typeof entry !== 'object' || entry === null) {
        return [];
      }

      const surface = lackName(Reflect.get(entry, 'surface'));
      const item = lackName(Reflect.get(entry, 'item'));
      return surface === ''
        ? []
        : [
            {
              surface,
              ...(item === '' ? {} : { item }),
              needs: count(Reflect.get(entry, 'needs')),
              has: count(Reflect.get(entry, 'has')),
            },
          ];
    });
  return { fit, lacks, more: count(Reflect.get(value, 'more')) ?? 0 };
}

/** A release of Omniview as three numbers, so that no word of a plugin's travels in it. */
export type HostVersion = {
  readonly major: number;
  readonly minor: number;
  readonly patch: number;
};

/** The release as a person reads it: 0.37 for 0.37.0, and 0.37.1 (`HostVersion.String` in the host words it the same). */
export const releaseName = ({ major, minor, patch }: HostVersion): string =>
  patch === 0
    ? `${String(major)}.${String(minor)}`
    : `${String(major)}.${String(minor)}.${String(patch)}`;

function readHostVersion(value: unknown): HostVersion | undefined {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  const parts: readonly unknown[] = [
    Reflect.get(value, 'major'),
    Reflect.get(value, 'minor'),
    Reflect.get(value, 'patch'),
  ];
  const [major, minor, patch] = parts;
  const isPart = (part: unknown): part is number =>
    typeof part === 'number' && Number.isSafeInteger(part) && part >= 0;

  return isPart(major) && isPart(minor) && isPart(patch) ? { major, minor, patch } : undefined;
}

const isProtocol = (value: unknown): value is number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value >= 1;

/**
 * The facts of a refusal by protocol number, read from what the host sent (an event's member, an inventory entry's): `undefined` unless the value is the plugin's protocol and a range of protocols, each a whole number from 1 and the
 * range's oldest no newer than its newest; `wire` is read where it is `true`, `waitsFor` where it is a plugin's id, and `minOmniview` where it is three whole numbers. Whatever else the object carries is not read.
 */
export function readIncompatibility(value: unknown, reason?: unknown): Incompatibility | undefined {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  const pluginProtocol: unknown = Reflect.get(value, 'pluginProtocol');
  const accepted: unknown = Reflect.get(value, 'accepted');
  if (!isProtocol(pluginProtocol) || typeof accepted !== 'object' || accepted === null) {
    return undefined;
  }

  const oldest: unknown = Reflect.get(accepted, 'oldest');
  const newest: unknown = Reflect.get(accepted, 'newest');
  if (!isProtocol(oldest) || !isProtocol(newest) || oldest > newest) {
    return undefined;
  }

  // The inventory's reason has the list; the event has the direction alone.
  const unfit = readUnfit(reason) ?? readUnfit({ fit: Reflect.get(value, 'fit') });
  const contract =
    Reflect.get(value, 'contract') === true
      ? { contract: true as const, ...(unfit === undefined ? {} : { unfit }) }
      : {};
  const facts: Incompatibility = { pluginProtocol, accepted: { oldest, newest }, ...contract };
  const minOmniview = readHostVersion(Reflect.get(value, 'minOmniview'));
  const waitsFor: unknown = Reflect.get(value, 'waitsFor');
  if (typeof waitsFor === 'string' && waitsFor !== '') {
    return minOmniview === undefined ? { ...facts, waitsFor } : { ...facts, waitsFor, minOmniview };
  }

  if (minOmniview !== undefined) {
    return { ...facts, minOmniview };
  }

  return Reflect.get(value, 'wire') === true ? { ...facts, wire: true } : facts;
}

/** The causes after which the window still has the plugin, as a failed entry of the kind `unloaded` that says why. A plugin that was uninstalled or turned off is not a failure: the window does not have it. */
export type GoneCause = Exclude<UnloadCause, 'uninstalled' | 'disabled'>;

export type LoadFailure = {
  readonly kind: LoadFailureKind;
  /** What the page says: one sentence. */
  readonly message: string;
  /** What the log says: the names or the text behind it. */
  readonly detail?: string | undefined;
  /** Only for `unloaded`: why the plugin is not there. */
  readonly cause?: GoneCause | undefined;
  /** Only for `unloaded` with the cause `incompatible`: the host's two numbers, which `message` words. */
  readonly incompatibility?: Incompatibility | undefined;
};

/** The causes that are words and nothing more: a plugin that is gone for one of them says the same sentence whenever the host says it. `incompatible` says its numbers too (`incompatibleFailure`). */
export type PlainGoneCause = Exclude<GoneCause, 'incompatible'>;

const SENTENCES: Readonly<Record<PlainGoneCause, string>> = {
  crashed: "The plugin process stopped unexpectedly, so its pages can't load data.",
  reloaded: 'The plugin is starting again. The page opens when it is ready.',
  failed: "The plugin could not start, so its pages can't load data.",
  timeout: "The plugin took too long to start, so its pages can't load data.",
};

/**
 * The failure of a plugin that is not there and will be wanted again: a crash (the mock's failed plugin, "The plugin process stopped unexpectedly, so its pages can't load data."; ch16 S89), a reload (its starting, "The plugin is
 * starting. The page opens when it is ready."), and a load that failed or ran out of time (the mock's failed plugin again, in the host's words for what the host reports: a code, never the plugin's text). A plugin that was
 * removed or turned off has no failure: it is a plugin the window does not have.
 */
export function unloadedFailure(cause: PlainGoneCause): LoadFailure {
  return { kind: 'unloaded', cause, message: SENTENCES[cause] };
}

/** The host's sentence for a plugin built for a protocol this Omniview does not run. It says no direction (older or newer): the person has the same two ways out in both, and this window offers neither. */
const INCOMPATIBLE_SENTENCE = 'This plugin was built for a different version of Omniview.';

/** The sentence of a plugin that waits for `owner`, the other plugin's name or id. */
export const waitsSentence = (owner: string, needsOmniview?: boolean, lacks?: boolean): string =>
  `Waits for ${owner}, which ${needsOmniview === true ? 'needs a newer Omniview' : lacks === true ? FIT_WORDS.missing : 'needs an update'}.`;

/** What is said instead where the window has no plugin by the id that one waits for, so that nothing is claimed of it. */
export const waitsUnavailableSentence = (owner: string): string =>
  `Waits for ${owner}, which is not available.`;

/** The app is what has to be updated, for this plugin or for the one it waits for. */
export const needsNewerOmniview = (facts: Incompatibility | undefined): boolean =>
  facts?.minOmniview !== undefined || facts?.unfit?.fit === 'too-new';

/**
 * The failure of a plugin built for another version of Omniview: the host's sentence, followed, where it was refused by protocol number, by the two versions the host decided on (the plugin's protocol and the range this Omniview
 * accepts), in words composed here from the numbers: the host sends none (`Incompatibility.String` in backend/pkg/plugin/types/protocol.go words the same for its log and the old shell's page, and a test of each side holds the one
 * sentence). One refused for its `wire` has a protocol this host runs, so its numbers are not said, one that `waitsFor` another says that, and one that needs a newer Omniview (`minOmniview`) says which and what to do.
 * Asking again cannot help, so no Retry is offered (`canRetry`).
 */
export function incompatibleFailure(facts: Incompatibility): LoadFailure {
  const { oldest, newest } = facts.accepted;
  const accepts =
    oldest === newest
      ? `protocol ${String(newest)}`
      : `protocols ${String(oldest)} to ${String(newest)}`;
  const spoken =
    facts.unfit !== undefined
      ? `This plugin ${FIT_WORDS[facts.unfit.fit]}.`
      : facts.wire === true
        ? INCOMPATIBLE_SENTENCE
        : `${INCOMPATIBLE_SENTENCE} It uses plugin protocol ${String(facts.pluginProtocol)}; this Omniview accepts ${accepts}.`;
  return {
    kind: 'unloaded',
    cause: 'incompatible',
    message:
      facts.waitsFor !== undefined
        ? waitsSentence(facts.waitsFor, needsNewerOmniview(facts), facts.unfit?.fit === 'missing')
        : facts.minOmniview !== undefined
          ? `Needs Omniview ${releaseName(facts.minOmniview)} or newer. Update Omniview, or install an earlier version of this plugin.`
          : spoken,
    incompatibility: facts,
  };
}

/**
 * Whether asking the host again can help. It cannot for a plugin built for a protocol this Omniview does not run: the same process would say the same number, so the page draws no Retry (a button that cannot work is not
 * offered, PU2) and the store asks the host for nothing. Every other failure may pass: the host starts the plugin again, or the interface is read again.
 */
export function canRetry(failure: LoadFailure): boolean {
  return failure.kind !== 'unloaded' || failure.cause !== 'incompatible';
}

/** The word on a refused plugin's chip; undefined keeps the word of a refusal by protocol. */
function incompatibleCaption(facts: Incompatibility | undefined): string | undefined {
  if (facts?.waitsFor !== undefined) {
    return 'Waiting';
  }

  if (needsNewerOmniview(facts)) {
    return 'Needs newer Omniview';
  }

  const fit = facts?.unfit?.fit;
  return fit === 'missing'
    ? 'Not compatible'
    : fit === 'too-old'
      ? 'Plugin needs update'
      : undefined;
}

type FailureWords = { readonly label: string; readonly caption: string; readonly faulted: boolean };

const UNLOADED_WORDS: Readonly<Record<GoneCause, FailureWords>> = {
  crashed: { label: 'stopped', caption: 'Stopped', faulted: true },
  reloaded: { label: 'starting again', caption: 'Starting again', faulted: false },
  failed: { label: 'did not start', caption: 'Did not start', faulted: true },
  timeout: { label: 'timed out', caption: 'Timed out', faulted: true },
  // The mock's state word for an incompatible plugin (ch16 S88, "Update required"): it is not on its way back, so it is a fault.
  incompatible: { label: 'update required', caption: 'Update required', faulted: true },
};

/**
 * What the places that list a plugin by name say of one that has no contribution: a word after its name in the rail, the caption of its row in the empty window, and whether it is a fault (the
 * error glyph) or only a plugin on its way back (a plugin that is reloading is the mock's starting, ch16 S89: nothing failed).
 */
export function failureWords(failure: LoadFailure): FailureWords {
  if (failure.kind !== 'unloaded') {
    return { label: 'did not load', caption: 'Did not load', faulted: true };
  }

  const words = UNLOADED_WORDS[failure.cause ?? 'crashed'];
  const caption =
    failure.cause === 'incompatible' ? incompatibleCaption(failure.incompatibility) : undefined;
  return caption === undefined
    ? words
    : { ...words, label: caption.toLowerCase().replace('omniview', 'Omniview'), caption };
}

/** How many of a refused bundle's names the message says, and how much of each: they are the bundle's own text. */
const SHOWN_NAMES = 8;
const SHOWN_NAME_LENGTH = 128;
const HIDDEN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu;

/** One name of a bundle's own text as a message says it: cut, and its control and format characters written out. */
function shownName(name: string): string {
  const cut = name.length > SHOWN_NAME_LENGTH ? `${name.slice(0, SHOWN_NAME_LENGTH)}…` : name;

  return cut.replace(HIDDEN, (hidden) => `\\u{${(hidden.codePointAt(0) ?? 0).toString(16)}}`);
}

function shownNames(names: readonly string[]): string {
  const shown = names.slice(0, SHOWN_NAMES).map(shownName).join(', ');

  return names.length > SHOWN_NAMES
    ? `${shown} and ${String(names.length - SHOWN_NAMES)} more`
    : shown;
}

/** A bundle that imports names the host does not serve. Thrown before the bundle runs. */
export class IncompatibleBundleError extends Error {
  readonly names: readonly string[];

  constructor(names: readonly string[]) {
    super(`The bundle imports ${shownNames(names)}, which this version does not serve`);
    this.name = 'IncompatibleBundleError';
    this.names = names;
  }
}

export class BundleTimeoutError extends Error {
  constructor(readonly milliseconds: number) {
    super(`The bundle did not finish loading in ${String(milliseconds)} ms`);
    this.name = 'BundleTimeoutError';
  }
}

/** The contribution a bundle handed over is not one this version understands. `problems` are what is wrong with it. */
export class ContractError extends Error {
  constructor(readonly problems: readonly string[]) {
    super(problems.join('; '));
    this.name = 'ContractError';
  }
}

/** The dev server of a plugin linked to its source could not give its page. `words` is a sentence, and for a failed build it is the build's own (SystemJS adds the URL to `message`, which the page never shows). */
export class DevServerError extends Error {
  constructor(readonly words: string) {
    super(words);
    this.name = 'DevServerError';
  }
}

/** SystemJS's words for a name it cannot resolve, which it then quotes whole, however long and whatever it holds, before `' from <the file that asked>` (system.js `throwUnresolved`). */
const UNRESOLVED = "Unable to resolve bare specifier '";
const NOT_READ =
  /\b(?:Error loading|Fetch error|Failed to fetch|NetworkError|did not instantiate|Importing a module script failed)\b|, loading https?:/i;

const firstLine = (text: string): string => (text.split('\n')[0] ?? '').slice(0, 240);

/** How much of a contribution's problem the page says. */
const PROBLEM_LIMIT = 240;

/** The first problem that names a page, to say which page was refused and why. It is admission's own sentence, in which the plugin's ids are cut and escaped. */
function refusedPage(problems: readonly string[]): string {
  const problem = problems.find((each) => each.startsWith('pages.'));
  if (problem === undefined) {
    return '';
  }

  return ` ${problem.length > PROBLEM_LIMIT ? `${problem.slice(0, PROBLEM_LIMIT)}…` : problem}`;
}

/** What a page has room for of a dev server's words: a build error can be a paragraph. */
const DEVELOPMENT_MESSAGE_LIMIT = 600;

/** The failure a thrown value means. Anything that is not one of the loader's own errors is read from its text, as SystemJS words its own. */
export function classify(error: unknown): LoadFailure {
  if (error instanceof IncompatibleBundleError) {
    return {
      kind: 'incompatible',
      message: 'This plugin was built for another version of the app. Update it.',
      detail: error.message,
    };
  }

  if (error instanceof BundleTimeoutError) {
    return { kind: 'timeout', message: 'The plugin took too long to load.', detail: error.message };
  }

  if (error instanceof ContractError) {
    return {
      kind: 'contract',
      message: `This plugin does not describe its pages in a way this version understands.${refusedPage(error.problems)}`,
      detail: error.message,
    };
  }

  if (error instanceof DevServerError) {
    const message =
      error.words.length > DEVELOPMENT_MESSAGE_LIMIT
        ? `${error.words.slice(0, DEVELOPMENT_MESSAGE_LIMIT)}…`
        : error.words;
    return { kind: 'development', message, detail: error.words };
  }

  const text = errorMessage(error);
  const unresolved = text.indexOf(UNRESOLVED);
  if (unresolved >= 0) {
    const start = unresolved + UNRESOLVED.length;
    const end = text.lastIndexOf("' from ");
    // One character more than is shown is taken, to know that it was cut.
    const name = text.slice(
      start,
      Math.min(end < start ? text.length : end, start + SHOWN_NAME_LENGTH + 1),
    );
    return {
      kind: 'incompatible',
      message: 'This plugin was built for another version of the app. Update it.',
      detail: `It imports ${shownName(name)}, which this version does not serve`,
    };
  }

  if (NOT_READ.test(text)) {
    return {
      kind: 'missing',
      message: "The plugin's interface could not be read.",
      detail: firstLine(text),
    };
  }

  return {
    kind: 'broken',
    message: "The plugin's interface failed to start.",
    detail: firstLine(text),
  };
}
