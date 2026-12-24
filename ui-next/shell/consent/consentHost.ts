import * as AppService from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/appservice';
import * as TelemetryBinding from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding';
import { runtimeClient } from '../settings/runtime';
import { HOST_SCOPE } from '../settings/model/types';
import { LEVEL_FIELD } from '../settings/view/PrivacySettings';
import { consentRecordOf, type ConsentRecord, type Sends } from './consentRules';

/** The levels the sheet offers, least shared first. `off` is not one: the sheet is for people who record on this computer. */
export const CHOICES = ['local', 'crash', 'error', 'all'] as const;
export type ConsentChoice = (typeof CHOICES)[number];

/** What the sheet asks of the host. */
export type ConsentHost = {
  /** What the host recorded, or nothing when it cannot say (then the sheet stays away). */
  readonly read: () => Promise<ConsentRecord | undefined>;
  /** What this build can send, or nothing when it cannot say (then the sheet stays away). */
  readonly sends: () => Promise<Sends | undefined>;
  /** Saves `level` as the telemetry level setting, so the hub and the plugins follow it as they do for a change in Settings, then records the answer. Rejects when either step failed. */
  readonly answer: (level: ConsentChoice) => Promise<void>;
  /** Records "Not now". */
  readonly dismiss: () => Promise<void>;
};

/** The host itself: the settings service for the level, the telemetry binding for the record. */
export const hostConsent: ConsentHost = {
  read: async () => {
    try {
      return consentRecordOf(await TelemetryBinding.ConsentSheet());
    } catch {
      return undefined;
    }
  },
  sends: async () => {
    try {
      return await AppService.GetSharing();
    } catch {
      return undefined;
    }
  },
  answer: async (level) => {
    const saved = await runtimeClient().commit(HOST_SCOPE, { [LEVEL_FIELD]: level });
    if (!saved.applied) {
      throw new Error(saved.message || 'The level was not applied.');
    }

    await TelemetryBinding.AnswerConsent(level);
  },
  dismiss: async () => TelemetryBinding.DismissConsent(),
};
