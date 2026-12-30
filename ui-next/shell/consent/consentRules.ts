// When the first-run consent sheet is due (plan 01 §2.2). Plain data in, one answer out: the host's record of what the person answered and when, and the clock.

/** What the host knows (`internal/telemetry/wails_consent.go`, `ConsentSheetState`). Times are milliseconds since the epoch; 0 means never. */
export type ConsentRecord = {
  /** The effective level: off, local, crash, error or all. */
  readonly level: string;
  /** The machine policy fixes the level. */
  readonly locked: boolean;
  /** False when the machine policy turns the sheet off (`consentPrompt: false`). */
  readonly promptAllowed: boolean;
  /** The consent_version the person last answered; 0 means never. */
  readonly answeredVersion: number;
  /** The consent_version of this build. */
  readonly currentVersion: number;
  /** The one line that says what changed since the answered version; empty when there is none. */
  readonly changed: string;
  /** When the sheet was last dismissed with "Not now". */
  readonly promptedAt: number;
  /** How many times the sheet was dismissed with "Not now". */
  readonly promptCount: number;
};

/** What this build can send to the Omniview team (`TelemetryBinding.GetSharing`): usage data, which is errors and performance, and crash reports. */
export type Sends = { readonly telemetry: boolean; readonly reports: boolean };

/** Why the sheet is shown: the first time, once more after "Not now", or because the catalogue changed since the person answered. */
export type ConsentReason = 'first' | 'again' | 'changed';

/** How long after "Not now" the sheet comes back, once. */
export const RECHECK_MS = 14 * 24 * 60 * 60 * 1000;

/** How long the window is interactive before the sheet may show. */
export const INTERACTIVE_MS = 10_000;

/** Why the sheet is due now, or nothing when it is not. It is never due at `off`, under a lock or when the policy turns it off. */
export function consentDue(record: ConsentRecord, now: number): ConsentReason | undefined {
  if (record.level === 'off' || record.locked || !record.promptAllowed) {
    return undefined;
  }

  if (record.answeredVersion === 0) {
    if (record.promptCount === 0) {
      return 'first';
    }

    return record.promptCount === 1 && now - record.promptedAt >= RECHECK_MS ? 'again' : undefined;
  }

  // A person who shares something sees the sheet again when the catalogue changed; one who keeps everything on this computer has nothing new to agree to.
  return record.answeredVersion < record.currentVersion && record.level !== 'local'
    ? 'changed'
    : undefined;
}

/** The record as the host sent it, or nothing for an answer that is not one: a field it does not know is never guessed. */
export function consentRecordOf(data: unknown): ConsentRecord | undefined {
  if (typeof data !== 'object' || data === null) {
    return undefined;
  }

  const {
    level,
    locked,
    promptAllowed,
    answeredVersion,
    currentVersion,
    changed,
    promptedAt,
    promptCount,
  } = data as Record<string, unknown>;
  if (
    typeof level !== 'string' ||
    typeof locked !== 'boolean' ||
    typeof promptAllowed !== 'boolean' ||
    typeof changed !== 'string' ||
    typeof answeredVersion !== 'number' ||
    typeof currentVersion !== 'number' ||
    typeof promptedAt !== 'number' ||
    typeof promptCount !== 'number'
  ) {
    return undefined;
  }

  return {
    level,
    locked,
    promptAllowed,
    answeredVersion,
    currentVersion,
    changed,
    promptedAt,
    promptCount,
  };
}
