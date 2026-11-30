import { onEventsReconnect } from '@omniviewdev/runtime/runtime';
import type { CommandContextV1, CommandResultV1 } from '@omniviewdev/runtime/ui/extensions/v1';
import { copyToClipboard, type NoticesStore } from '../../shell';
import { line } from '../../shell/core/notices/text';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand, ExtensionRun } from './extensionAuthority';
import { messageOf, tell } from './extensionDiagnostics';
import { plainAnswer } from './extensionFeature';
import { loadExtensionFeature, type Feature } from './extensionRoleLoader';

// A command is a contributor's code that runs because a person chose a menu item. The host asks first when the offer declares a question (in the manifest's words, in its own dialog), runs the code with the facts of the point and the few things the host offers
// (`CommandContextV1`), gives up after a deadline, and tells what came of it. Until the run STARTS (the person answered, the surface verified what it must) it depends on the choice: its contributor, its offer, the facts it asked for and the page it was chosen in must stand, or nothing runs
// and nothing is said. From then on it depends on none of that, and four things stop it (`ExtensionAuthority.beginRun`): its contributor's load ending, its offer being turned off, the window's connection to the host being lost, and the deadline, which alone is told.
// What a command asks of its own plugin's backend it asks through its copy of the runtime (`extensionRuntime.ts`); the owner's page, credentials and connection are not here. Nothing in this file runs until an item is chosen.

/** How long a command may run before the host gives up on it. */
export const COMMAND_DEADLINE_MS = 60_000;
/** The longest `message` or `reason` of an outcome. */
const MAX_TEXT = 512;
/** The most text `copyText` puts on the clipboard, in bytes. */
const MAX_COPY = 64 * 1024;
/** What `openPage` takes of the parameters of a page: how many, and how long each is. */
const MAX_PARAMS = 16;
const MAX_PARAM = 1024;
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

/** The demands a person answered the offer's question for, which is the only way a command that declares one runs (`carryOutCommand`). */
const confirmed = new WeakSet<ExtensionDemand>();
const started = new WeakSet<ExtensionDemand>();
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
  // A command whose offer declares a question runs only for a demand the person answered it for: whatever calls this, the question cannot be skipped.
  if (declaration.kind !== 'menu' || declaration.action.kind !== 'command' || binding.placement !== 'context-menu' || started.has(demand) ||
      (declaration.action.confirm !== undefined && !confirmed.has(demand)) || !authority.current(demand)) {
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
      call = await loadExtensionFeature(authority, demand, work.signal);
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

/** The question the host asks before a command runs: the offer's own words, and the plugin it is from. */
export type CommandQuestion = {
  readonly title: string;
  readonly message: string;
  /** The verb of the confirm command and only the verb. */
  readonly verb: string;
  /** The confirm command is drawn in the danger tone and the focus starts on Cancel. */
  readonly destructive: boolean;
  /** What it is about: the item, who it is from ("From <Contributor>") and, when the surface has words for what it was chosen for (a row, an object, a page, a terminal), those words, and nothing otherwise. */
  readonly subject: { readonly name: string; readonly kind: string; readonly meta?: string | undefined };
};
/** The question on screen, new for each one, so that a dialog shown again starts clean. */
export type OpenCommandQuestion = CommandQuestion & { readonly id: number };

/**
 * What the window knows of the commands it runs, for every menu there is: which items run now (a second choice of one that does is ignored, from whichever menu it is made in, and an item that runs says so when its menu opens), and the one question that is open. Framework-free: React reads the
 * question through `useSyncExternalStore` (`ExtensionCommandQuestion.tsx`).
 */
export type ExtensionCommands = {
  /** Whether the item runs now. A key names the item and what it was chosen for (`extensionMenu.ts`). */
  readonly running: (key: string) => boolean;
  /** Marks the item as running and answers the function that ends it; nothing when it runs already. */
  readonly begin: (key: string) => (() => void) | undefined;
  /** Called after each change of what runs. Answers the stop. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Puts the question on screen and answers whether the person confirmed. A person who leaves, a `signal` that ends and a question that is already open all answer no. */
  readonly ask: (question: CommandQuestion, signal: AbortSignal) => Promise<boolean>;
  readonly question: {
    readonly getSnapshot: () => OpenCommandQuestion | null;
    readonly subscribe: (listener: () => void) => () => void;
    /** The person said yes. */
    readonly confirm: () => void;
    /** The person said no, or left (Cancel, Close, Escape). */
    readonly cancel: () => void;
  };
};

function createExtensionCommands(): ExtensionCommands {
  const running = new Set<string>();
  const runs = new Set<() => void>();
  const asked = new Set<() => void>();
  let open: { readonly shown: OpenCommandQuestion; readonly settle: (confirmed: boolean) => void } | null = null;
  let count = 0;
  const watch = (listeners: Set<() => void>) => (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };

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
    subscribe: watch(runs),
    ask: async (question, signal) => new Promise<boolean>(resolve => {
      if (open !== null || signal.aborted) {
        resolve(false);
        return;
      }

      count += 1;
      const settle = (confirmed: boolean) => {
        signal.removeEventListener('abort', leave);
        open = null;
        tell(asked);
        resolve(confirmed);
      };

      const leave = () => {
        settle(false);
      };

      const entry = { shown: { ...question, id: count }, settle };
      open = entry;
      signal.addEventListener('abort', leave, { once: true });
      tell(asked);
    }),
    question: {
      getSnapshot: () => open?.shown ?? null,
      subscribe: watch(asked),
      confirm: () => {
        open?.settle(true);
      },
      cancel: () => {
        open?.settle(false);
      },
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
  readonly commands: ExtensionCommands;
  readonly notices: NoticesStore;
  readonly host: CommandHost;
  /** Whether the surface the item was chosen in still stands: asked until the command starts, and not after. */
  readonly current: () => boolean;
  /** Asked before the code is given the facts: a surface that must check them first says whether they may be given. */
  readonly authorize?: () => Promise<boolean>;
};

/** What the question says when the words the offer declared for it are nothing once the host's text gate has cleaned them. */
const NO_WORDS = 'The plugin did not say what this does.';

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
 * What a chosen command comes to: the host's question when the offer declares one (the words are the manifest's, and nothing of the contributor has run), then the command, then a notice in the contributor's name, titled with the item and what it was chosen for: its `message`, or "<label> finished.", as
 * information; its `reason`, or the host's sentence, as an error; and the host's own words first when it put text on the clipboard. A choice that no longer stands says nothing while the question shows and the code loads. A command that has STARTED says what it came to wherever the person is by then.
 * The item is released and the demand ends with the choice, however it ends.
 */
export async function carryOutCommand(choice: CommandChoice, demand: ExtensionDemand): Promise<void> {
  const { authority, commands, notices, host, current, release, about } = choice;
  const { binding } = demand;
  const { declaration } = binding;
  const contributor = contributorOf(binding);
  const stands = () => current() && authority.current(demand);
  const where = line(about, 80);
  try {
    const confirm = declaration.kind === 'menu' && declaration.action.kind === 'command' ? declaration.action.confirm : undefined;
    if (confirm) {
      const answered = await commands.ask({
        title: line(confirm.title, 120) || line(declaration.label, 120),
        message: line(confirm.body, 1024) || NO_WORDS,
        verb: line(confirm.verb, 32) || 'Run',
        destructive: confirm.destructive === true,
        subject: { name: line(declaration.label, 80), kind: `From ${line(host.name(contributor), 80)}`, ...(where === '' ? {} : { meta: where }) },
      }, demand.signal);
      if (!answered || !stands()) {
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
