import { Events } from '@omniviewdev/runtime/runtime';
import { createContext } from 'react';
import * as TelemetryBinding from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';

// The effective telemetry level and what decided it, as the host publishes it (`internal/telemetry/level.go`): the person's choice, lowered or fixed by the machine
// policy, or set for the process by an environment variable. The Privacy page reads it to say when the choice in settings is not the level in effect.

/** What decided the level in effect. */
export type LevelSource = 'settings' | 'policy' | 'env' | 'remote';

export type EffectiveLevel = {
  /** off, local, crash, error or all. */
  readonly level: string;
  /** The machine policy fixes the level: the person cannot change it. */
  readonly locked: boolean;
  readonly source: LevelSource;
  /** Set when the machine policy file is there but cannot be used, so it does not apply. The host words it; the page shows it as given. */
  readonly policyWarning?: string;
};

/** Where the page reads the level in effect: once when it is drawn, then each change the host publishes. */
export type LevelReader = {
  readonly read: () => Promise<EffectiveLevel | undefined>;
  /** Calls back with each level the host publishes; returns what stops it. */
  readonly subscribe: (listener: (state: EffectiveLevel) => void) => () => void;
};

const SOURCES: readonly string[] = ['settings', 'policy', 'env', 'remote'];

/** The host's answer as a level the page can trust, or nothing: a field it does not know reads as no answer, never as a guess. */
export function effectiveLevelOf(data: unknown): EffectiveLevel | undefined {
  if (typeof data !== 'object' || data === null) {
    return undefined;
  }

  const { level, locked, source, policyWarning } = data as Record<string, unknown>;
  if (
    typeof level !== 'string' ||
    level === '' ||
    typeof locked !== 'boolean' ||
    typeof source !== 'string' ||
    !SOURCES.includes(source)
  ) {
    return undefined;
  }

  const state: EffectiveLevel = { level, locked, source: source as LevelSource };
  return typeof policyWarning === 'string' && policyWarning !== ''
    ? { ...state, policyWarning }
    : state;
}

/** The host itself: its telemetry binding for the first read, and its `telemetry/level` event after that. */
export const hostLevelReader: LevelReader = {
  read: async () => {
    try {
      return effectiveLevelOf(await TelemetryBinding.Level());
    } catch {
      return undefined;
    }
  },
  subscribe: (listener) =>
    Events.On('telemetry/level', ({ data }) => {
      const state = effectiveLevelOf(data);
      if (state !== undefined) {
        listener(state);
      }
    }),
};

/** The reader the Privacy page uses: the host's, unless a test hands it another. */
export const LevelReaderContext = createContext<LevelReader>(hostLevelReader);
