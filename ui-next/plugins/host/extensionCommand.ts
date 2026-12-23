import { commandExportOf, placementTakes } from '@omniviewdev/runtime/internal/extensions-v2';
import { onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { CommandContextV1, CommandResultV1 } from '@omniviewdev/runtime/ui/extensions/v2';
import { confirmExtensionCommand } from '../../../packages/omniviewdev-runtime/src/action/host';
import { copyToClipboard, type NoticesStore } from '../../shell';
import { line } from '../../shell/core/notices/text';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand, ExtensionRun } from './extensionAuthority';
import { commandActionOf } from './extensionDeclarations';
import { messageOf, tell } from './extensionDiagnostics';
import { plainAnswer } from './extensionFeature';
import { loadExtensionFeature, type Feature } from './extensionRoleLoader';
import { MAX_PARAM, MAX_PARAMS } from './openLimits';

// A command is a contributor's code that runs because a person chose a menu item. When the offer requires it, the native broker must approve the choice before the host loads contributor code. The command runs with the facts of the point and the few things the host offers
// (`CommandContextV1`), gives up after a deadline, and tells what came of it. Until the run STARTS (the person answered, the surface verified what it must) it depends on the choice: its contributor, its offer, the facts it asked for and the page it was chosen in must stand, or nothing runs
// and nothing is said. From then on it depends on none of that, and four things stop it (`ExtensionAuthority.beginRun`): its contributor's load ending, its offer being turned off, the window's connection to the host being lost, and the deadline, which alone is told.
// What a command asks of its own plugin's backend it asks through its copy of the runtime (`extensionRuntime.ts`); the owner's page, credentials and connection are not here. Nothing in this file runs until an item is chosen.

/** How long a command may run before the host gives up on it. */
export const COMMAND_DEADLINE_MS = 60_000;
/** The longest `message` or `reason` of an outcome. */
const MAX_TEXT = 512;
/** The most text `copyText` puts on the clipboard, in bytes. */
const MAX_COPY = 64 * 1024;
/** The most pages one run may open. */
const MAX_OPEN = 8;
const DEADLINE = Symbol('command deadline');

/** What the window offers a command beyond the facts: the name of the plugin it is from, and a page of that plugin to open. */
export type CommandHost = {
  readonly name: (contributor: string) => string;
  /** Opens a page of the contributor in a new tab, read in `connection` when it names one. False when the contributor has no such page. */
  readonly openPage: (contributor: string, page: string, params: Readonly<Record<string, string>>, connection: string | undefined) => boolean;
};

/** The run was fenced: its choice no longer stands, so nothing is said of it. Only the host's own checks throw it. */
class Fenced extends Error {
  constructor() {
    super('Command unavailable');
  }
}

/** Native approval is consumed by the one live demand that requested it. */
const confirmed = new WeakSet<ExtensionDemand>();
const started = new WeakSet<ExtensionDemand>();
const pendingConsent = new WeakSet<ExtensionAuthority>();
const contributorOf = (binding: ExtensionBinding): string => binding.offer.slice(0, binding.offer.indexOf('/'));

/**
 * Validate only this exact answer, as a feature's is: no getter runs and no object of the contributor is kept. A `message` or a `reason` is at most 512 characters and goes through the host's text gate, since it is drawn.
 * `undefined` for anything that is not an outcome in the SDK's words.
 */
function outcomeOf(raw: unknown, check: () => void): CommandResultV1 | undefined {
  const answer = plainAnswer(raw, check);
  if (!answer) {
    return undefined;
  }

  const { keys, own } = answer;
  const ok = own('ok');
  if (ok === true && keys.every(key => key === 'ok' || key === 'message')) {
    const message = keys.includes('message') ? own('message') : '';
    if (typeof message !== 'string' || message.length > MAX_TEXT) {
      return undefined;
    }

    const said = line(message, MAX_TEXT);
    return Object.freeze<CommandResultV1>(said === '' ? { ok: true } : { ok: true, message: said });
  }

  if (ok === false && keys.length === 2 && keys.includes('reason')) {
    const reason = own('reason');
    if (typeof reason !== 'string' || reason.length > MAX_TEXT || reason.trim() === '') {
      return undefined;
    }

    return Object.freeze<CommandResultV1>({ ok: false, reason: line(reason, MAX_TEXT) || 'It failed.' });
  }

  return undefined;
}

/** The parameters a command gives `openPage`: a few short texts. */
function paramsOf(value: unknown): Readonly<Record<string, string>> {
  if (value === undefined) {
    return {};
  }

  const entries = value !== null && typeof value === 'object' && !Array.isArray(value) ? Object.entries(value) : undefined;
  if (!entries || entries.length > MAX_PARAMS || entries.some(([key, each]) => typeof each !== 'string' || key.length > MAX_PARAM || each.length > MAX_PARAM)) {
    throw new TypeError(`openPage takes at most ${String(MAX_PARAMS)} parameters, each text of at most ${String(MAX_PARAM)} characters.`);
  }

  return Object.fromEntries(entries as ReadonlyArray<readonly [string, string]>);
}

/** What a command that ran comes to: its outcome, and how many characters it put on the clipboard, which the host says in the notice whatever the command says. */
export type CommandOutcome = CommandResultV1 & { readonly copied?: number };

/**
 * Runs the command a person chose, once. It resolves to the command's outcome: what the contributor answered, and also what the host says for a run that did not answer (its code threw, or did not load, or did not finish within the deadline, or answered something that is not an outcome),
 * each recorded in the diagnostics as a failure of `<plugin>/<offer>`. It REJECTS when the run was fenced, and then nothing was recorded or is to be said. `authorize` is asked after the code is loaded and before it is given the facts (a surface that must check them first).
 * The run STARTS when that is answered: until then the demand it was chosen with must stand (its contributor, offer, facts and page); from then on the demand has ended and only the run's own signal says (`ExtensionAuthority.beginRun`), with the connection to the host and the deadline.
 */
export async function runExtensionCommand(authority: ExtensionAuthority, demand: ExtensionDemand, host: CommandHost, authorize?: () => Promise<boolean>): Promise<CommandOutcome> {
  const { binding, signal } = demand;
  const { declaration } = binding;
  const command = commandActionOf(declaration);
  // A command whose offer declares a question runs only for a demand the person answered it for: whatever calls this, the question cannot be skipped.
  if (command === undefined || !placementTakes(binding.placement, 'command') || started.has(demand) ||
      !authority.current(demand) || (command.confirm !== undefined && !confirmed.delete(demand))) {
    throw new Fenced();
  }

  started.add(demand);
  const contributor = contributorOf(binding);
  const work = new AbortController();
  let run: ExtensionRun | undefined;
  // Before the start the choice must stand; after it only the run's own signal says.
  const choiceStands = () => run ? !run.signal.aborted : !signal.aborted && authority.current(demand);
  const stands = () => !work.signal.aborted && choiceStands();
  const check = () => {
    if (!stands()) {
      throw new Fenced();
    }
  };

  // What the contributor may do besides compute: nothing once the run is fenced or over, whatever it kept; at most eight pages and one copy of text for a run.
  let opened = 0;
  let copying = false;
  let copied: number | undefined;
  const context: CommandContextV1 = Object.freeze({
    signal: work.signal,
    openPage: (page: string, params?: Readonly<Record<string, string>>, connection?: string) => {
      check();
      if (typeof page !== 'string' || page === '' || page.length > 128 || (connection !== undefined && typeof connection !== 'string')) {
        throw new TypeError('openPage takes the name of a page and, when it has one, the connection.');
      }

      const given = paramsOf(params);
      if (opened >= MAX_OPEN) {
        throw new RangeError(`A command opens at most ${String(MAX_OPEN)} pages.`);
      }

      if (!host.openPage(contributor, page, given, connection)) {
        throw new Error(`${host.name(contributor)} has no page ${line(page, 128)}.`);
      }

      opened += 1;
    },
    copyText: async (text: string) => {
      check();
      if (typeof text !== 'string' || text.length > MAX_COPY || (text.length > MAX_COPY / 3 && new Blob([text]).size > MAX_COPY)) {
        throw new RangeError('copyText takes text of at most 64 KiB.');
      }

      if (copying) {
        throw new RangeError('A command copies text once.');
      }

      copying = true;
      if (!await copyToClipboard(text)) {
        throw new Error('The clipboard isn\'t available here.');
      }

      copied = text.length;
    },
  });

  let refuse: (() => void) | undefined;
  let stopTransport: (() => void) | undefined;
  const stop = () => {
    work.abort();
  };

  signal.addEventListener('abort', stop, { once: true });
  const timer = setTimeout(() => {
    work.abort(DEADLINE);
  }, COMMAND_DEADLINE_MS);
  const at = performance.now();
  let recorded = false;

  async function invoke(): Promise<CommandResultV1> {
    let call: Feature;
    try {
      // An offer that carries a command has the export that holds it.
      call = await loadExtensionFeature(authority, demand, commandExportOf(declaration)!, work.signal);
    } catch {
      // Withdrawn, which ends the run itself, or the contributor's code did not load: the loader recorded that, and it is the contributor's.
      recorded = true;
      return { ok: false, reason: 'Its code could not be loaded.' };
    }

    if (authorize && !await authorize()) {
      throw new Fenced();
    }

    check();
    // THE START: the person answered and the surface verified what it must. The demand ends here, with the menu, the page and the facts it came from, and the run depends on its contributor's load, its offer's switch, the connection to the host and the deadline.
    signal.removeEventListener('abort', stop);
    const going = authority.beginRun(demand);
    if (going === undefined) {
      throw new Fenced();
    }

    run = going;
    run.signal.addEventListener('abort', stop, { once: true });
    stopTransport = onEventsReconnect(stop);
    try {
      // The contributor's own function: whatever it throws, or answers, is its own. A promise is awaited and nothing else is, so that no `then` of an object it answers is asked for.
      const raw: unknown = call(demand.input, context);
      const answer = outcomeOf(raw instanceof Promise ? await raw : raw, check);
      if (answer === undefined) {
        authority.diagnostics.failed(binding, 'command', undefined, 'Its answer was not a valid outcome.');
        recorded = true;
        return { ok: false, reason: 'Its answer was not a valid outcome.' };
      }

      return answer;
    } catch (thrown) {
      check(); // A run that was fenced answers nothing, however it ended.
      if (thrown instanceof Fenced) {
        throw thrown;
      }

      authority.diagnostics.failed(binding, 'command', thrown);
      recorded = true;
      return { ok: false, reason: messageOf(thrown) };
    }
  }

  let result!: CommandOutcome;
  let fenced = false;
  try {
    const stopped = new Promise<never>((_, reject) => {
      refuse = () => {
        reject(new Fenced());
      };

      work.signal.addEventListener('abort', refuse, { once: true });
    });
    let outcome: CommandResultV1;
    try {
      outcome = await Promise.race([invoke(), stopped]);
    } catch (error) {
      // The deadline is the one end of a run that the host tells of: the host ended it itself and the choice still stands.
      if (work.signal.reason !== DEADLINE || !choiceStands()) {
        throw error;
      }

      const sentence = `It did not finish within ${String(COMMAND_DEADLINE_MS / 1000)} s.`;
      authority.diagnostics.failed(binding, 'command', undefined, sentence);
      recorded = true;
      outcome = { ok: false, reason: sentence };
    }

    if (outcome.ok) {
      authority.diagnostics.timed(binding, 'command', performance.now() - at);
    } else if (!recorded) {
      authority.diagnostics.failed(binding, 'command', undefined, outcome.reason);
    }

    result = copied === undefined ? outcome : Object.freeze({ ...outcome, copied });
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', stop);
    if (refuse) {
      work.signal.removeEventListener('abort', refuse);
    }

    stopTransport?.();
    work.abort(); // The outcome was copied or refused: a finished run has no continuing authority. A listener of the contributor's own signal runs here, and may withdraw it.
    fenced = run?.signal.aborted === true;
    run?.end();
  }

  if (fenced) {
    throw new Fenced();
  }

  return result;
}

/** Ask the native broker once, with the live lease's exact scope and projected facts, never dialog prose. */
async function askNativeConsent(authority: ExtensionAuthority, demand: ExtensionDemand, contributor: string, about: string | undefined): Promise<boolean> {
  if (pendingConsent.has(authority)) {
    return false;
  }

  const target = authority.commandScope(demand);
  if (target === undefined) {
    return false;
  }

  const { binding, input, signal } = demand;
  const { point, offer, ownerGeneration, contributorGeneration } = binding;
  const label = line(about, 80);
  pendingConsent.add(authority);
  try {
    let leave!: (value: false) => void;
    const left = new Promise<false>((resolve) => {
      leave = resolve;
    });
    const call = confirmExtensionCommand(contributor, {
      point, offer, ownerGeneration, contributorGeneration, input,
      target: label === '' ? target : { ...target, label },
    });

    const cancel = () => {
      leave(false);
      void call.cancel().catch(() => { /* A lost transport cannot keep the choice alive. */ });
    };

    if (signal.aborted) {
      cancel();
    } else {
      signal.addEventListener('abort', cancel, { once: true });
    }

    try {
      const decision = await Promise.race<unknown>([call, left]);
      return decision === true;
    } finally {
      signal.removeEventListener('abort', cancel);
    }
  } catch {
    // No native presenter, a closed transport, or an invalid reply cannot approve execution.
    return false;
  } finally {
    pendingConsent.delete(authority);
  }
}

/**
 * What a run is recorded under in the window's record of what runs: the offer at its point, the contributor's load, and what it was chosen for. A menu says its subject, its connection and the scope key of its row or page. An item of a bar is chosen for the host alone and has
 * none of the rest, so it runs once at a time in the window, whatever tab the person is in.
 */
export function commandKey(binding: ExtensionBinding, chosenFor: { readonly subject: string; readonly connection?: string | undefined; readonly scopeKey?: string | undefined }): string {
  return JSON.stringify([binding.point, binding.offer, binding.contributorGeneration, chosenFor.subject, chosenFor.connection ?? null, chosenFor.scopeKey ?? null]);
}

/** The items currently busy in this window, including commands waiting for native consent. */
export type ExtensionCommands = {
  /** Whether the item runs now. A key names the item and what it was chosen for (`extensionMenu.ts`). */
  readonly running: (key: string) => boolean;
  /** Marks the item as running and answers the function that ends it; nothing when it runs already. */
  readonly begin: (key: string) => (() => void) | undefined;
  /** Called after each change of what runs. Answers the stop. */
  readonly subscribe: (listener: () => void) => () => void;
};

function createExtensionCommands(): ExtensionCommands {
  const running = new Set<string>();
  const runs = new Set<() => void>();

  return {
    running: key => running.has(key),
    begin: key => {
      if (running.has(key)) {
        return undefined;
      }

      running.add(key);
      tell(runs);
      let ended = false;
      return () => {
        if (!ended) {
          ended = true;
          running.delete(key);
          tell(runs);
        }
      };
    },
    subscribe: listener => {
      runs.add(listener);
      return () => {
        runs.delete(listener);
      };
    },
  };
}

const windows = new WeakMap<ExtensionAuthority, ExtensionCommands>();

/** The commands of the window that an authority belongs to: one record for every menu of it, made when it is first asked for. A contribution is given neither the authority nor this. */
export function commandsOf(authority: ExtensionAuthority): ExtensionCommands {
  let commands = windows.get(authority);
  if (!commands) {
    windows.set(authority, commands = createExtensionCommands());
  }

  return commands;
}

/** What the menu helper tells a surface of a command that was chosen: how to end the item's busy state, and what it was chosen for, in the words a person reads (the owner's name for the row, the title of the page, a terminal's title), or nothing when nobody has such words. Never a key. */
export type CommandChosen = { readonly release: () => void; readonly about: string | undefined };

/** What a surface hands over with the choice of a command. */
export type CommandChoice = CommandChosen & {
  readonly authority: ExtensionAuthority;
  readonly notices: NoticesStore;
  readonly host: CommandHost;
  /** Whether the surface the item was chosen in still stands: asked until the command starts, and not after. */
  readonly current: () => boolean;
  /** Asked before the code is given the facts: a surface that must check them first says whether they may be given. */
  readonly authorize?: () => Promise<boolean>;
};

/** What a title of a notice holds at most (`LIMITS.title` of the notices model), and what joins the item to what it was chosen for. */
const TITLE = 80;
const JOIN = ' · ';
/** What the subject keeps of a title when the item and the subject do not both fit: a name of that many characters is whole. The item is cut to the rest. */
const SUBJECT_KEPT = 40;

/**
 * The title of the notice that tells what a chosen item came to: the item, and what it was chosen for when the surface has words for it (`<item> · <subject>`), in at most 80 characters. When the two do not fit it is the item that is cut, and the subject keeps its words (up to 40
 * characters, and what the item leaves unused when that is more), so that the same item chosen for two things is two notices, not one that repeats, however long its label is.
 */
export function noticeTitle(label: string, about: string | undefined): string {
  const item = line(label, TITLE);
  const subject = line(about, TITLE);
  if (subject === '') {
    return item;
  }

  const room = TITLE - JOIN.length;
  const kept = line(subject, Math.max(room - item.length, SUBJECT_KEPT));
  return `${line(item, room - kept.length)}${JOIN}${kept}`;
}

/**
 * What a chosen command comes to: native consent when required, then the command, then a notice in the contributor's name, titled with the item and what it was chosen for: its `message`, or "<label> finished.", as
 * information; its `reason`, or the host's sentence, as an error; and the host's own words first when it put text on the clipboard. A choice that no longer stands says nothing while the question shows and the code loads. A command that has STARTED says what it came to wherever the person is by then.
 * The item is released and the demand ends with the choice, however it ends.
 */
export async function carryOutCommand(choice: CommandChoice, demand: ExtensionDemand): Promise<void> {
  const { authority, notices, host, current, release, about } = choice;
  const { binding } = demand;
  const { declaration } = binding;
  const contributor = contributorOf(binding);
  try {
    if (commandActionOf(declaration)?.confirm !== undefined) {
      if (started.has(demand) || !current() || !await askNativeConsent(authority, demand, contributor, about) ||
          !current() || !authority.current(demand)) {
        return;
      }

      confirmed.add(demand);
    }

    const outcome = await runExtensionCommand(authority, demand, host, choice.authorize);
    const title = noticeTitle(declaration.label, about);
    const clipboard = outcome.copied === undefined ? '' : `Copied ${String(outcome.copied)} characters to the clipboard. `;
    const producer = notices.forSource(contributor);
    if (outcome.ok) {
      const said = `${clipboard}${outcome.message ?? `${line(declaration.label, 80)} finished.`}`;
      producer.notify({ title, detail: said, details: said, severity: 'info', initiator: 'user' });
    } else {
      const said = `${clipboard}${outcome.reason}`;
      producer.notify({ title, detail: said, details: said, severity: 'error', initiator: 'user' });
    }
  } catch (error) {
    // Fenced: the choice was withdrawn, replaced or changed under it before it started, or the run it became was stopped, and the person is told nothing of it. Anything else is a defect of the host's own code, which the console says.
    if (!(error instanceof Fenced)) {
      console.error('[extensions] a command could not be carried out', error);
    }
  } finally {
    release();
    authority.endDemand(demand);
  }
}
