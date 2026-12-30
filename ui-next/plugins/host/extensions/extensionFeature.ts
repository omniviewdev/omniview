import {
  isPlacementOf,
  PLACEMENTS,
  placementTakes,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type { ExtensionAuthority, ExtensionDemand } from './extensionAuthority';
import { linkedOfferOf, pluginOf } from './extensionDeclarations';
import { linkedFor } from './extensionLinked';
import {
  EXTENSION_DEADLINE_MS,
  EXTENSION_TIMEOUT,
  loadExtensionFeature,
} from './extensionRoleLoader';
import { weigh } from '../panel/portSize';

export type ExtensionFeatureResult =
  | { readonly label: string; readonly value: string }
  | { readonly text: string };
const unavailable = () => new Error('Feature unavailable');
/** Why an extension of a plugin whose other extension did not answer in time is not called: it is held back until that one returns, and the Extensions page and Problems say so, where it was once silent. */
const HELD_BACK =
  'Another extension of the same plugin did not answer in time, so this one is held back until it does.';

/** The call was withdrawn. Only the host's own checks throw it: whatever else comes out of the contributor's function is what it threw. */
class Withdrawn extends Error {
  constructor() {
    super('Feature unavailable');
  }
}

type Fault = { readonly thrown?: unknown; readonly message?: string };
const claimed = new WeakSet<ExtensionDemand>();
const timedOut = new WeakMap<readonly string[], number>();
/** A card that waits for a lane: the plugin it is of, and how it is given one. */
type Waiting = { readonly plugin: string; readonly take: () => void };
const sections = new WeakMap<
  ExtensionAuthority,
  { readonly running: string[]; readonly waiting: Set<Waiting> }
>();

/** Every card a page can show: the owner's Overview and the host's point of the resource. */
const CARDS =
  PLACEMENTS['overview-section'].caps.surface + PLACEMENTS['resource-section'].caps.surface;
const LANES = 2;

/**
 * Reserve one of the automatic lanes for a card before code I/O; menus never enter this queue. A free lane goes to the longest waiting card of a plugin that runs none, so that the cards of one plugin that do not answer hold one lane while another's waits. The lanes are given once the cards of one
 * draw have all asked, not as each asks.
 */
async function reserveSection(
  authority: ExtensionAuthority,
  plugin: string,
  signal: AbortSignal,
): Promise<() => void> {
  const queue = sections.get(authority) ?? { running: [], waiting: new Set<Waiting>() };
  sections.set(authority, queue);
  const give = () => {
    while (queue.running.length < LANES && queue.waiting.size) {
      const waiting = [...queue.waiting];
      (waiting.find((one) => !queue.running.includes(one.plugin)) ?? waiting[0]).take();
    }
  };

  return new Promise((resolve, reject) => {
    const entry: Waiting = {
      plugin,
      take: () => {
        signal.removeEventListener('abort', cancel);
        queue.waiting.delete(entry);
        queue.running.push(plugin);
        resolve(() => {
          queue.running.splice(queue.running.indexOf(plugin), 1);
          give();
        });
      },
    };

    function cancel() {
      queue.waiting.delete(entry);
      reject(unavailable());
    }

    if (signal.aborted || queue.running.length + queue.waiting.size >= CARDS) {
      cancel();
    } else {
      queue.waiting.add(entry);
      signal.addEventListener('abort', cancel, { once: true });
      queueMicrotask(give);
    }
  });
}

/** What `plainAnswer`'s `own` says of a member that is not an own, enumerable data property. */
export const NOT_DATA = Symbol('not own data');

/**
 * The reader of an answer that must be exactly plain data, for what a contributor's function answers (a feature's text or label and value, a command's outcome): an object whose prototype is `Object.prototype` or none, read through its own keys and its own data properties, so that no getter,
 * `toString` or `then` of the contributor's runs. `check` is called after each step that a trap of a proxy could use to withdraw the call, and throws when it was. `undefined` for anything that is not such an object; `own` is `NOT_DATA` for a member that is an accessor, inherited or not enumerable.
 */
export function plainAnswer(
  raw: unknown,
  check: () => void,
):
  | { readonly keys: ReadonlyArray<string | symbol>; readonly own: (key: string) => unknown }
  | undefined {
  check();
  if (!raw || typeof raw !== 'object') {
    return undefined;
  }

  const prototype: unknown = Object.getPrototypeOf(raw);
  check();
  if (prototype !== null && prototype !== Object.prototype) {
    return undefined;
  }

  const keys = Reflect.ownKeys(raw);
  check();
  return {
    keys,
    own: (key) => {
      const entry = Object.getOwnPropertyDescriptor(raw, key);
      check();
      return entry?.enumerable && Object.hasOwn(entry, 'value')
        ? (entry.value as unknown)
        : NOT_DATA;
    },
  };
}

/** Validate only this exact result. Traps can invalidate authority; never read a getter, stringify a peer object or inspect an exception. */
function scalarResult(raw: unknown, section: boolean, check: () => void): ExtensionFeatureResult {
  const answer = plainAnswer(raw, check);
  if (!answer) {
    throw unavailable();
  }

  const { keys, own } = answer;
  if (
    section
      ? keys.length !== 2 || !keys.includes('label') || !keys.includes('value')
      : keys.length !== 1 || keys[0] !== 'text'
  ) {
    throw unavailable();
  }

  function text(key: string, limit: number) {
    const value = own(key);
    if (typeof value !== 'string' || value.length > limit) {
      throw unavailable();
    }

    return value;
  }

  const result = section
    ? { label: text('label', 256), value: text('value', 4096) }
    : { text: text('text', 4096) };
  if (typeof weigh(result, 16 * 1024, 4096) !== 'number') {
    throw unavailable();
  }

  return Object.freeze(result);
}

/** One explicit information choice or one admitted visible card. Code can be shared; a call, result or error never is. */
export async function evaluateExtensionFeature(
  authority: ExtensionAuthority,
  demand: ExtensionDemand,
  authorize?: () => Promise<boolean>,
): Promise<ExtensionFeatureResult> {
  if (document.hidden || claimed.has(demand) || !authority.current(demand)) {
    throw unavailable();
  }

  const { binding, signal } = demand;
  const declaration = binding.declaration;
  const section = declaration.kind === 'section' && isPlacementOf('section', binding.placement);
  if (
    !section &&
    !(
      declaration.kind === 'menu' &&
      declaration.action.kind === 'info' &&
      placementTakes(binding.placement, 'info')
    )
  ) {
    throw unavailable();
  }

  claimed.add(demand);
  if (timedOut.has(binding.featureExports)) {
    authority.diagnostics.failed(binding, 'evaluate', undefined, HELD_BACK);
    throw unavailable();
  }

  const work = new AbortController();
  const retire = () => {
    work.abort();
  };

  const hide = () => {
    if (document.hidden) {
      authority.endDemand(demand);
    }
  };

  const check = () => {
    if (work.signal.aborted || signal.aborted || document.hidden || !authority.current(demand)) {
      throw new Withdrawn();
    }
  };

  let invoking = false;
  let quarantined = false;
  let release: (() => void) | undefined;
  let refuse: (() => void) | undefined;
  let fault: Fault | undefined;
  let took = 0;
  signal.addEventListener('abort', retire, { once: true });
  document.addEventListener('visibilitychange', hide);
  let timer: ReturnType<typeof setTimeout> | undefined;

  async function evaluate() {
    const call = await loadExtensionFeature(authority, demand, declaration.id, work.signal);
    check();
    // A sibling may have timed out while this caller was queued or sharing the role load.
    if (timedOut.has(binding.featureExports)) {
      fault = { message: HELD_BACK };
      throw unavailable();
    }

    if (authorize) {
      // A cold role load can outlive the terminal's native resource or the binding. Authorize the exact row before disclosing input.
      if (!(await authorize())) {
        throw unavailable();
      }

      check();
      if (timedOut.has(binding.featureExports)) {
        fault = { message: HELD_BACK };
        throw unavailable();
      }
    }

    invoking = true;
    const began = performance.now();
    let judging = false;
    try {
      const linked = linkedOfferOf(declaration);
      // A section that reads links is given its rows beside its facts.
      const raw: unknown = call(
        demand.input,
        linked ? linkedFor(authority.linkedOf(demand), linked) : work.signal,
      );
      // Do not let the Promise assimilation algorithm read a surplus `then` getter on a synchronous scalar record.
      // Real PromiseLike results settle first; an obsolete settlement is never inspected, even if it's a proxy.
      const primary = section ? 'label' : 'text';
      let direct: boolean;
      try {
        check();
        direct = raw !== null && typeof raw === 'object' && Object.hasOwn(raw, primary);
        check();
      } catch {
        // A provider or descriptor trap can synchronously withdraw its own invocation. Do not look up `then` on its
        // obsolete result. Observe a genuine, already-started Promise's rejection without assimilating a stale thenable.
        try {
          void Promise.prototype.then.call(raw, undefined, () => undefined);
        } catch {
          /* Not a native Promise. */
        }

        throw new Withdrawn();
      }

      const result: unknown = direct ? raw : await raw;
      judging = true;
      const answer = scalarResult(result, section, check);
      took = performance.now() - began;
      return answer;
    } catch (error) {
      // In here the host throws `Withdrawn` and nothing else but the judgement of the answer: the rest is what the contributor's function threw or rejected with.
      if (!(error instanceof Withdrawn)) {
        fault = judging
          ? {
              message: section
                ? 'Its answer was not a valid label and value.'
                : 'Its answer was not a valid text.',
            }
          : { thrown: error };
      }

      throw error;
    } finally {
      invoking = false;
      if (quarantined) {
        const remaining = timedOut.get(binding.featureExports)! - 1;
        if (remaining) {
          timedOut.set(binding.featureExports, remaining);
        } else {
          timedOut.delete(binding.featureExports);
        }
      }
    }
  }

  let result: ExtensionFeatureResult;
  try {
    if (section) {
      release = await reserveSection(authority, pluginOf(binding.offer), work.signal);
    }

    check();
    // The time a call has begins when it can be made: a card that waited for a lane has all of it.
    timer = setTimeout(() => {
      if (invoking) {
        quarantined = true;
        timedOut.set(binding.featureExports, (timedOut.get(binding.featureExports) ?? 0) + 1);
      }

      work.abort(EXTENSION_TIMEOUT);
    }, EXTENSION_DEADLINE_MS);
    const stopped = new Promise<never>((_, reject) => {
      refuse = () => {
        reject(unavailable());
      };

      work.signal.addEventListener('abort', refuse, { once: true });
    });
    result = await Promise.race([evaluate(), stopped]);
    check();
  } catch {
    // A contributor that did not answer in time is quarantined; any other reason to give up (a withdrawal, a role that did not load, a queue) is not its answer.
    const failed =
      fault ??
      (quarantined
        ? { message: `It did not answer within ${String(EXTENSION_DEADLINE_MS / 1000)} s.` }
        : undefined);
    if (failed) {
      authority.diagnostics.failed(binding, 'evaluate', failed.thrown, failed.message);
    }

    throw unavailable();
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', retire);
    document.removeEventListener('visibilitychange', hide);
    if (refuse) {
      work.signal.removeEventListener('abort', refuse);
    }

    release?.();
    work.abort(); // The scalar was copied or rejected. A completed invocation has no continuing authority.
  }

  // A cooperative abort listener can synchronously withdraw this binding. Do not publish even a validated, copied result then.
  if (document.hidden || signal.aborted || !authority.current(demand)) {
    throw unavailable();
  }

  authority.diagnostics.timed(binding, 'evaluate', took);

  return result;
}
