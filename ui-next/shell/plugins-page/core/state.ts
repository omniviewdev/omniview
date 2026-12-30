import type { PluginEntry } from '../../../plugins/loader/pluginStore';
import {
  failureWords,
  FIT_WORDS,
  incompatibleFailure,
  needsNewerOmniview,
  releaseName,
  unloadedFailure,
  type Fit,
  type GoneCause,
  type LoadFailure,
  type Unfit,
} from '../../../plugins/loader/failure';
import { SENTENCES } from './words';
import type { Cause, Installed, State, StateKind, Tone } from './types';

// The one state of a plugin as the page says it (ch16 S133, S135: the state word of a row, the chip of the header, the status lane). Where it comes from, in this order:
//   1. the host says the plugin is being removed (`plugin/unloaded`: uninstalled, not yet gone from the inventory) or holds it in the phase Uninstalling;
//   2. the person turned it off (`enabled` is false in the inventory): that is the person's choice and outranks whatever the process did on its way out;
//   3. the window's plugin store says the plugin's interface is gone or did not load: the SAME entry the rail reads, with the rail's words (`failureWords`), so the page and the rail cannot say two things of one plugin;
//   4. the phase the host holds the plugin in (`ui-next/shell/plugins-page/core/events.ts` lists them).
// A store entry that is still loading says nothing: the interface being read is the window's business, not a state of the plugin. Every word is the host's own, and nothing a plugin wrote is in a state.

export type StateInput = {
  readonly installed: Installed;
  /** What the window's plugin store says of this plugin, if it holds it (a plugin that is off, or the product's own, is not in it). */
  readonly entry: PluginEntry | undefined;
  /** The host said the plugin is being uninstalled and the inventory has not yet stopped listing it. */
  readonly removing: boolean;
};

type Facts = {
  readonly kind: StateKind;
  readonly word: string;
  readonly tone: Tone;
  readonly busy: boolean;
  readonly cause?: Cause | undefined;
  readonly title: (name: string) => string;
  readonly sentence: string;
};

const FACTS: Readonly<
  Record<
    | 'running'
    | 'starting'
    | 'recovering'
    | 'stopping'
    | 'degraded'
    | 'disabled'
    | 'stopped'
    | 'removing'
    | 'unknown'
    | 'build',
    Facts
  >
> = {
  running: {
    kind: 'running',
    word: '',
    tone: 'success',
    busy: false,
    title: (name) => `${name} is running`,
    sentence: SENTENCES.running,
  },
  starting: {
    kind: 'starting',
    word: 'Starting',
    tone: 'neutral',
    busy: true,
    title: (name) => `Starting ${name}…`,
    sentence: SENTENCES.starting,
  },
  recovering: {
    kind: 'starting',
    word: 'Recovering',
    tone: 'neutral',
    busy: true,
    title: (name) => `Starting ${name} again…`,
    sentence: SENTENCES.recovering,
  },
  stopping: {
    kind: 'stopping',
    word: 'Stopping',
    tone: 'neutral',
    busy: true,
    title: (name) => `Stopping ${name}…`,
    sentence: SENTENCES.stopping,
  },
  degraded: {
    kind: 'degraded',
    word: 'Degraded',
    tone: 'warning',
    busy: false,
    title: (name) => `${name} is running with errors`,
    sentence: SENTENCES.degraded,
  },
  disabled: {
    kind: 'disabled',
    word: 'Disabled',
    tone: 'neutral',
    busy: false,
    title: (name) => `${name} is disabled`,
    sentence: SENTENCES.disabled,
  },
  stopped: {
    kind: 'stopped',
    word: 'Stopped',
    tone: 'neutral',
    busy: false,
    title: (name) => `${name} is stopped`,
    sentence: SENTENCES.stopped,
  },
  removing: {
    kind: 'removing',
    word: 'Removing',
    tone: 'neutral',
    busy: true,
    title: (name) => `Removing ${name}…`,
    sentence: SENTENCES.removing,
  },
  unknown: {
    kind: 'unknown',
    word: 'Unknown',
    tone: 'neutral',
    busy: false,
    title: (name) => `${name} is in a state this version does not know`,
    sentence: SENTENCES.unknown,
  },
  build: {
    kind: 'failed',
    word: 'Build failed',
    tone: 'error',
    busy: false,
    cause: 'build',
    title: (name) => `${name} failed to build`,
    sentence: SENTENCES.build,
  },
};

const GONE_TITLES: Readonly<Record<GoneCause, (name: string) => string>> = {
  crashed: (name) => `${name} stopped`,
  reloaded: (name) => `Starting ${name} again…`,
  failed: (name) => `${name} didn't start`,
  timeout: (name) => `${name} took too long to start`,
  incompatible: (name) => `${name} is not compatible with this version of Omniview`,
};

const FIT_TITLES: Readonly<Record<Fit, string>> = {
  'too-new': FIT_WORDS['too-new'],
  'too-old': 'needs an update',
  missing: FIT_WORDS.missing,
};
const FIT_SENTENCES: Readonly<Record<Fit, string>> = {
  'too-new': 'Update Omniview, or install an earlier version of this plugin.',
  'too-old': 'Install another version of this plugin.',
  missing: 'Update Omniview, or install another version of this plugin.',
};

/** A manifest of a later Omniview is said with its first key, which is what its author would ask about. */
function fitSentence(fit: Fit, unfit: Unfit | undefined): string {
  const lack = unfit?.lacks[0];
  if (fit === 'too-old' || lack?.surface !== 'plugin.yaml' || lack.item === undefined) {
    return FIT_SENTENCES[fit];
  }

  return `plugin.yaml has "${lack.item.replace(/^key:/, '')}", which this Omniview does not know. ${FIT_SENTENCES[fit]}`;
}

const done = (facts: Facts, name: string): State => ({
  kind: facts.kind,
  word: facts.word,
  tone: facts.tone,
  busy: facts.busy,
  cause: facts.cause,
  title: facts.title(name),
  sentence: facts.sentence,
  faulted: facts.tone === 'error',
});

/** The state of a plugin the host says is gone or could not start: the rail's word for the cause, and the host's sentence for it (the failure's own, so that a refusal by protocol says its two versions). A plugin that is starting again is work, and nothing failed; one the host refused for its protocol is a fault of its own kind, for which no Retry is drawn. */
function goneState(failure: LoadFailure, name: string): State {
  const cause = failure.cause ?? 'crashed';
  const words = failureWords(failure);
  const facts = failure.incompatibility;
  const needed = facts?.minOmniview;
  const fit = facts?.waitsFor === undefined ? facts?.unfit?.fit : undefined;
  return {
    kind: cause === 'reloaded' ? 'starting' : cause === 'incompatible' ? 'incompatible' : 'failed',
    word: words.caption,
    tone: words.faulted ? 'error' : 'neutral',
    busy: !words.faulted,
    cause,
    title:
      fit !== undefined
        ? `${name} ${FIT_TITLES[fit]}`
        : needed === undefined || facts?.waitsFor !== undefined
          ? GONE_TITLES[cause](name)
          : `${name} needs Omniview ${releaseName(needed)} or newer`,
    sentence: fit !== undefined ? fitSentence(fit, facts?.unfit) : failure.message,
    waitsFor: failure.incompatibility?.waitsFor,
    needsOmniview: needsNewerOmniview(facts) ? true : undefined,
    fit,
    ownerLacks: facts?.waitsFor !== undefined && facts.unfit?.fit === 'missing' ? true : undefined,
    faulted: words.faulted,
  };
}

/** How much of a refused id the sentence repeats: the id is the name of a directory on disk, not text the host wrote. */
const MAX_REFUSED_ID = 64;

/**
 * The state of a plugin the host refused because its id breaks the plugin id rule: the host's sentence and the rule it breaks (`idRefusal`, the host's own sentence of the rule), with the id quoted as inert text and cut. No Retry is drawn for
 * it (`actionsOf`): the same id would be refused again.
 */
function refusedState(installed: Installed, rule: string): State {
  const points = Array.from(installed.id);
  const shown =
    points.length > MAX_REFUSED_ID
      ? `${points.slice(0, MAX_REFUSED_ID - 1).join('')}…`
      : installed.id;
  return {
    kind: 'failed',
    word: 'Not valid',
    tone: 'error',
    busy: false,
    cause: 'id-refused',
    title: `${installed.name} cannot run on this version of Omniview`,
    sentence: `This plugin's id ${JSON.stringify(shown)} is not valid for this version of Omniview: ${rule.endsWith('.') ? rule : `${rule}.`}`,
    faulted: true,
  };
}

/** The state of a plugin the host holds back on an installation that was cut off and that it could not end: a person ends it (`HeldActions`). */
function interruptedState(name: string, process: Installed['interruptedProcess']): State {
  return {
    kind: 'failed',
    word: 'Held back',
    tone: 'error',
    busy: false,
    cause: 'interrupted',
    title: `${name} is held back`,
    sentence:
      process === undefined
        ? 'Its installation was cut off and Omniview could not finish it.'
        : `Its installation was cut off. ${process.pid === 0 ? 'A process of it' : `Process ${String(process.pid)} (${process.path})`} from before may still be running, so nothing was moved. Quit that process or restart the computer; Omniview finishes this when it starts after that.`,
    faulted: true,
  };
}

/** The state of a plugin whose interface did not load: the window's own sentence for why (a kind and a sentence, never the text behind it). */
function interfaceState(sentence: string, name: string): State {
  return {
    kind: 'failed',
    word: 'Did not load',
    tone: 'error',
    busy: false,
    cause: 'interface',
    title: `${name} didn't load`,
    sentence,
    faulted: true,
  };
}

function phaseState(installed: Installed): State {
  const { name, phase } = installed;
  switch (phase) {
    case 'Running':
      return done(FACTS.running, name);
    case 'Starting':
    case 'Validating':
    case 'Installing':
    case 'Building':
      return done(FACTS.starting, name);
    case 'Recovering':
      return done(FACTS.recovering, name);
    case 'Stopping':
      return done(FACTS.stopping, name);
    case 'Degraded':
      return done(FACTS.degraded, name);
    case 'Stopped':
    case 'Installed':
      return done(FACTS.stopped, name);
    case 'Failed':
      return goneState(unloadedFailure('failed'), name);
    case 'BuildFailed':
      return done(FACTS.build, name);
    case 'Uninstalling':
      return done(FACTS.removing, name);
    default:
      return done(FACTS.unknown, name);
  }
}

/** The one state of a plugin. Pure: the same inputs say the same state. */
export function stateOf({ installed, entry, removing }: StateInput): State {
  const { name } = installed;
  if (removing) {
    return done(FACTS.removing, name);
  }

  // Before the person's choice: one that is turned off is still held, and still has to be ended.
  if (installed.interrupted !== undefined) {
    return interruptedState(name, installed.interruptedProcess);
  }

  if (!installed.enabled && installed.phase !== 'Uninstalling') {
    return done(FACTS.disabled, name);
  }

  if (installed.idRefusal !== undefined) {
    return refusedState(installed, installed.idRefusal);
  }

  // The inventory says which way it does not fit, which the event does not; and a plugin with no page has no entry at all.
  if (installed.incompatible !== undefined && installed.phase === 'Failed') {
    return goneState(incompatibleFailure(installed.incompatible), name);
  }

  if (entry?.phase === 'failed') {
    const { failure } = entry;
    return failure.kind === 'unloaded'
      ? goneState(failure, name)
      : interfaceState(failure.message, name);
  }

  return phaseState(installed);
}
