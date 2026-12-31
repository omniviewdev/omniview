import { serialise as serialisePanel, type PanelState } from '../core/panel';
import { migrate, type Migration, type TabsStore } from '../core/tabs';
import { SESSION_VERSION, type PersistedSession } from './types';
import { isRecord, errorMessage } from '../core/values';

// The session as a document: what is written, and how a text is read back into one. The version comes first, `migrate` brings an older one up to the current one step at a time (the tab model's
// own `migrate`, which reads the version and applies a step for each version), and a text that cannot be brought up is never half used. What each part holds is for its own model to read: this
// document only says whether it is a session at all.

export { SESSION_VERSION };

/** The steps from older versions of the wrapper, keyed by the version they start from. Version 2 is what 0.37 writes, the first release that has one: it kept the plugin of the rail apart from the tab on screen, and the step to version 3 drops it, because the tab says it. */
export const MIGRATIONS: Readonly<Record<number, Migration>> = Object.freeze({
  2: ({ rail: _rail, ...value }) => ({ ...value, version: 3 }),
});

export type SessionParts = {
  /** The model itself: it alone knows what an older build can draw of a tab (`serialise`). */
  readonly tabs: Pick<TabsStore, 'serialise'>;
  readonly panel: PanelState;
  readonly terminalScreenReader: boolean;
  /** `PersistedSession.sets`. */
  readonly sets?: readonly unknown[] | undefined;
  /** What the document held that this build does not know (`ReadResult`): a build that a person goes back from finds it again. */
  readonly others?: Readonly<Record<string, unknown>> | undefined;
};

/** What the window saves: the two models' own snapshots and the choice no model owns (the Terminal's screen reader mode). Nothing that means "now" (the models leave out page state, flags and the output of a session). */
export function serialiseSession({
  tabs,
  panel,
  terminalScreenReader,
  sets,
  others,
}: SessionParts): PersistedSession {
  return {
    ...others,
    version: SESSION_VERSION,
    tabs: tabs.serialise(),
    panel: serialisePanel(panel),
    terminalScreenReader,
    ...(sets === undefined || sets.length === 0 ? {} : { sets }),
  };
}

export type ReadOptions = {
  /** The version this build reads. Default: `SESSION_VERSION`. A test says another, to have something to migrate from. */
  readonly current?: number | undefined;
  readonly steps?: Readonly<Record<number, Migration>> | undefined;
};

export type ReadResult =
  /** Nothing was saved. */
  | { readonly kind: 'none' }
  /** A document of the current version. Its parts are as they were saved, for the models to read; one that was never written is `undefined`. */
  | {
      readonly kind: 'saved';
      readonly tabs: unknown;
      readonly panel: unknown;
      readonly terminalScreenReader: boolean;
      readonly sets: unknown;
      /** Every other member, as it was saved. */
      readonly others: Readonly<Record<string, unknown>>;
    }
  /** A text that is not a session this build can use: not JSON, not a document, no whole-number version, a version it cannot reach, a part that is not a document. */
  | {
      readonly kind: 'unusable';
      readonly reason: 'unreadable' | 'foreign-version';
      readonly detail: string;
    };

/** Reads the text a place held. A value that is nothing (`undefined`, the JSON `null`) is `none`; every other way of not being a session is `unusable`, with why. */
export function readSession(text: string | undefined, options: ReadOptions = {}): ReadResult {
  if (text === undefined) {
    return { kind: 'none' };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch (error) {
    return {
      kind: 'unusable',
      reason: 'unreadable',
      detail: `the saved text is not JSON (${errorMessage(error)})`,
    };
  }

  const migrated = migrate(parsed, {
    current: options.current ?? SESSION_VERSION,
    steps: options.steps ?? MIGRATIONS,
  });
  if (!migrated.ok) {
    return migrated.reason === 'missing'
      ? { kind: 'none' }
      : { kind: 'unusable', reason: migrated.reason, detail: migrated.detail };
  }

  const { version: _version, tabs, panel, terminalScreenReader, sets, ...others } = migrated.value;
  for (const [name, part] of [
    ['tabs', tabs],
    ['panel', panel],
  ] as const) {
    if (part !== undefined && !isRecord(part)) {
      return {
        kind: 'unusable',
        reason: 'unreadable',
        detail: `the ${name} of the saved session is not an object`,
      };
    }
  }

  // A value that is not a yes or a no is the default, off: it is one choice, and no reason to refuse the tabs and the panel that came with it.
  return {
    kind: 'saved',
    tabs,
    panel,
    terminalScreenReader: terminalScreenReader === true,
    sets,
    others,
  };
}
