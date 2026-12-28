import { line } from '../../../shell/core/notices/text';
import type { ExtensionBinding } from './extensionAuthority';

// What the window records of each contribution it runs, so that a failure, a refusal or a slow render is attributed to `<plugin>/<offer>` at `<owner>/<point>` and is not lost (EX4). The authority owns one of these for the window and
// answers `describe`; the places that run a contribution (the role loader, the feature call, the related read, the view's boundary) write into it, and the Problems tool and the Extensions page read it. It holds data and words
// only: it never runs, reads or keeps anything of a contribution's code beyond the one line, through the host's text gate, that an Error's own `message` gives.

/** The steps of a contribution's life that take time or can fail: its code is read and linked (`load`), a view is drawn (`render`), a section or an information item answers (`evaluate`), a view's related read answers (`read`), a menu command runs (`command`). */
export type ExtensionStage = 'load' | 'render' | 'evaluate' | 'read' | 'command';

export type ExtensionRecord = {
  /** `<owner>/<point>|<plugin>/<offer>`: the binding, whatever its generation. */
  readonly key: string;
  readonly point: string;
  readonly offer: string;
  /** The latest failure, until the step that failed completes (`timed`) or the contribution is withdrawn. `at` is when it began. */
  readonly failure?: {
    readonly stage: ExtensionStage;
    readonly sentence: string;
    readonly message: string;
    readonly at: number;
  };
  /** Present while the latest load took more than `SLOW_LOAD_MS` or the latest render more than `SLOW_RENDER_MS`. */
  readonly slow?: {
    readonly stage: 'load' | 'render';
    readonly ms: number;
    readonly sentence: string;
  };
  /** The latest time of each step, in whole milliseconds. */
  readonly timings: Readonly<Partial<Record<ExtensionStage, number>>>;
};

/** The same object until something in it changes. `failures` counts the changes of the set of failures (one more, one less, or another sentence) and of nothing else: a time is not one. */
export type ExtensionDiagnosticsSnapshot = {
  readonly records: ReadonlyMap<string, ExtensionRecord>;
  readonly failures: number;
};

/** What a person calls the parts of a contribution: the plugin that offers it and the offer, the plugin that owns the point and the point. Already through the host's text gate: they are the plugins' own words. */
export type ExtensionNames = {
  readonly contributor: string;
  readonly offer: string;
  readonly owner: string;
  readonly point: string;
  readonly sidebar?: boolean;
};

// A page of a sidebar stands in a tree of its plugin and not under the point's name, and a plugin with one page is called by it: the sentence says what a person sees there.
const whatOf = ({ contributor, offer, sidebar }: ExtensionNames): string =>
  sidebar && offer === contributor ? contributor : `${contributor} › ${offer}`;
const whereOf = ({ owner, point, sidebar }: ExtensionNames): string =>
  sidebar ? owner : `${owner} › ${point}`;

/** A load slower than this is slow (`extension-runtime-v1.md`, "Bounds", "Scheduling": slow at 1 s). */
export const SLOW_LOAD_MS = 1000;
/** A first render slower than this is slow (`extension-runtime-v1.md`, "Bounds", "Scheduling": slow at 50 ms). */
export const SLOW_RENDER_MS = 50;
/** The records one window keeps (`extension-runtime-v1.md`, "Bounds", "Problems": at most 128): a withdrawn contribution's record goes with it, so this only bounds a window that runs very many. */
export const MAX_RECORDS = 128;
/** The longest `message` of a thrown Error that a sentence carries. */
export const MAX_MESSAGE = 200;

const NON_ERROR = 'It threw a non-Error value.';
const NO_MESSAGE = 'It threw an Error with no message.';
const thousands = new Intl.NumberFormat('en-US');

export const recordKey = ({ point, offer }: Pick<ExtensionBinding, 'point' | 'offer'>): string =>
  `${point}|${offer}`;

/**
 * What a thrown value says, as one line of at most 200 characters through the host's text gate (`line`: terminal escapes, bidirectional overrides, zero-width and private-use characters gone): the Error's own `message`, read as a data property (no getter, no
 * `toString`, no stack runs). Anything that is not an Error says that it is not one. The code that threw is another plugin's, so a trap on the value is answered by the same words as a value that is not an Error.
 */
export function messageOf(thrown: unknown): string {
  try {
    if (thrown instanceof Error) {
      const said = line(Object.getOwnPropertyDescriptor(thrown, 'message')?.value, MAX_MESSAGE);
      return said === '' ? NO_MESSAGE : said;
    }
  } catch {
    /* A trap of a proxy: the value says nothing of itself. */
  }

  return NON_ERROR;
}

/** Calls each listener, one after the other, whatever the others do. A listener that throws is said on the console and costs nobody else their call, and the caller never sees it: a throw out of here could reach the boundary of the owner's page. */
export function tell(listeners: Iterable<() => void>): void {
  for (const listener of [...listeners]) {
    try {
      listener();
    } catch (error) {
      console.error('[extensions] a listener of the extensions threw', error);
    }
  }
}

/** The records of one window. */
export class ExtensionDiagnostics {
  #snapshot: ExtensionDiagnosticsSnapshot = { records: new Map(), failures: 0 };
  readonly #listeners = new Set<() => void>();

  /** `describe` gives the names of a binding that the window still admits and nothing for one it does not: a withdrawn contribution records nothing, however late its answer arrives. */
  constructor(
    private readonly describe: (binding: ExtensionBinding) => ExtensionNames | undefined,
  ) {}

  readonly getSnapshot = (): ExtensionDiagnosticsSnapshot => this.#snapshot;

  /** Called after every change; answers the function that stops it. */
  readonly subscribe = (listener: () => void): (() => void) => {
    this.#listeners.add(listener);
    return () => {
      this.#listeners.delete(listener);
    };
  };

  /** A step took `ms`: it is the latest time of that step, the step is not failing any more, and the record says `slow` while a load or a render is over its limit. */
  timed(binding: ExtensionBinding, stage: ExtensionStage, ms: number): void {
    const names = this.describe(binding);
    if (!names) {
      return;
    }

    const rounded = Math.round(ms);
    const slowStage = stage === 'load' || stage === 'render' ? stage : undefined;
    this.#write(binding, (before) => {
      const failure = before.failure?.stage === stage ? undefined : before.failure;
      const slow =
        slowStage !== undefined && rounded > (slowStage === 'load' ? SLOW_LOAD_MS : SLOW_RENDER_MS)
          ? {
              stage: slowStage,
              ms: rounded,
              sentence: `${whatOf(names)} took ${thousands.format(rounded)} ms to ${slowStage} in ${whereOf(names)}.`,
            }
          : before.slow?.stage === stage
            ? undefined
            : before.slow;
      if (
        before.timings[stage] === rounded &&
        failure === before.failure &&
        slow?.ms === before.slow?.ms &&
        slow?.stage === before.slow?.stage
      ) {
        return before;
      }

      const { key, point, offer } = before;
      return {
        key,
        point,
        offer,
        timings: { ...before.timings, [stage]: rounded },
        ...(failure === undefined ? {} : { failure }),
        ...(slow === undefined ? {} : { slow }),
      };
    });
  }

  /**
   * A step failed. `thrown` is what was thrown, if anything was (it goes to the console as it is, for whoever wrote the plugin); `message` is the host's own word for a failure nothing was thrown for. The record keeps one sentence, and
   * the same failure said again changes nothing.
   */
  failed(
    binding: ExtensionBinding,
    stage: ExtensionStage,
    thrown: unknown,
    message?: string,
  ): void {
    const names = this.describe(binding);
    if (!names) {
      return;
    }

    const said = message ?? messageOf(thrown);
    console.error(`[extensions] ${binding.offer} at ${binding.point}`, thrown ?? said);
    const sentence = `${whatOf(names)} failed in ${whereOf(names)}: ${said}`;
    this.#write(binding, (before) =>
      before.failure?.stage === stage && before.failure.sentence === sentence
        ? before
        : { ...before, failure: { stage, sentence, message: said, at: Date.now() } },
    );
  }

  /** The contribution was withdrawn or replaced: nothing that was recorded of it holds for what comes next. */
  forget(binding: ExtensionBinding): void {
    const key = recordKey(binding);
    const record = this.#snapshot.records.get(key);
    if (record) {
      const records = new Map(this.#snapshot.records);
      records.delete(key);
      this.#publish(records, record.failure !== undefined);
    }
  }

  #write(binding: ExtensionBinding, change: (before: ExtensionRecord) => ExtensionRecord): void {
    const key = recordKey(binding);
    const before = this.#snapshot.records.get(key) ?? {
      key,
      point: binding.point,
      offer: binding.offer,
      timings: {},
    };
    const after = change(before);
    if (after === before) {
      return;
    }

    const records = new Map(this.#snapshot.records);
    // The most recently written record is the last.
    records.delete(key);
    records.set(key, after);
    let failures = after.failure !== before.failure;
    if (records.size > MAX_RECORDS) {
      // The oldest record that says nothing is wrong, else the oldest.
      let evict: string | undefined;
      for (const [candidate, record] of records) {
        evict ??= candidate;
        if (record.failure === undefined && record.slow === undefined) {
          evict = candidate;
          break;
        }
      }

      if (evict !== undefined) {
        failures ||= records.get(evict)?.failure !== undefined;
        records.delete(evict);
      }
    }

    this.#publish(records, failures);
  }

  #publish(records: ReadonlyMap<string, ExtensionRecord>, failures: boolean): void {
    this.#snapshot = {
      records,
      failures: failures ? this.#snapshot.failures + 1 : this.#snapshot.failures,
    };
    tell(this.#listeners);
  }
}
