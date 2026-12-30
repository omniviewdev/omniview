import type {
  diffRecords,
  formatUnit,
  isSeverity,
  isStatusRole,
  justBefore,
  parseInstant,
} from '@omniviewdev/kit';

// The functions of the kit that the helpers of this folder call. The helpers do not import them: this package imports nothing of the kit at run time, because the kit carries a stylesheet, and `@omniviewdev/runtime/api` is what the stable build loads and a plugin's test
// run imports (`scripts/ui-flavour.test.mjs`, `scripts/check-ui-v2.ts`). The caller hands them over, as it hands over its words: a window and a plugin both have the kit, so each passes the kit's own functions, including `isStatusRole` for live status and `formatUnit` for a scene that draws numeric chips.
// Each helper takes the members it calls and no more (`Pick<GraphKit, 'parseInstant'>`). Only the kit's types are named here.

export type GraphKit = {
  /** Unix microseconds at the instant, or nothing for text that is not an instant. */
  readonly parseInstant: typeof parseInstant;
  /** The caller's formatter for numeric chip declarations. */
  readonly formatUnit?: typeof formatUnit | undefined;
  /** The last instant before an instant. */
  readonly justBefore: typeof justBefore;
  /** What differs between two records, as the rows the kit's comparison draws. */
  readonly diffRecords: typeof diffRecords;
  /** The kit's guard for a recorded status role. Without it a word is plain text. */
  readonly isStatusRole?: typeof isStatusRole | undefined;
  /** The kit's guard for a step of the severity scale. Without it a count of findings is not drawn. */
  readonly isSeverity?: typeof isSeverity | undefined;
};
