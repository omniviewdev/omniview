import type { TimeInstant, TimeSpan } from './instant';

/** How much room the strip takes: `standard` is the full strip with its key; `compact` is one controls row and a short strip. */
export type TimeSize = 'standard' | 'compact';

/**
 * One stretch of the range and what is known about it. Time that no band covers is not drawn and reads as `unknown`: the strip never
 * says "observed" for time the caller did not say was.
 *
 * - `observed`: something was watching, so a change in this time would have been seen.
 * - `partial`: some of what could change was not watched (`note` says which).
 * - `not-observed`: nothing was watching (`reason` says why): a gap.
 * - `before-start`: the time before the record begins. The strip marks where it ends.
 */
export type TimeBand =
  | { readonly kind: 'observed'; readonly span: TimeSpan }
  | { readonly kind: 'partial'; readonly span: TimeSpan; readonly note?: string | undefined }
  | { readonly kind: 'not-observed'; readonly span: TimeSpan; readonly reason?: string | undefined }
  | { readonly kind: 'before-start'; readonly span: TimeSpan; readonly note?: string | undefined };

/**
 * One bar of the change density: how many changes fall in the bucket that starts at `from`. `dated: false` marks changes that were
 * found after a gap, so the time they happened at is unknown; they are drawn hollow and hatched, never at a precise time.
 */
export type TimeBucket = {
  readonly from: TimeInstant;
  readonly count: number;
  readonly dated?: boolean | undefined;
};

/** What is known about one instant, from the bands the caller gave. */
export type TimeCoverage =
  | { readonly state: 'observed' }
  | { readonly state: 'partial'; readonly span: TimeSpan; readonly note: string }
  /** `lastKnown` is the last instant before the gap at which the history was watching: the state to show for a time inside it. */
  | {
      readonly state: 'not-observed';
      readonly span: TimeSpan;
      readonly reason: string;
      readonly lastKnown: TimeInstant;
    }
  | { readonly state: 'before-start'; readonly span: TimeSpan; readonly note: string }
  /** No band covers the instant, or no bands were given. */
  | { readonly state: 'unknown' };

/**
 * Where a handle may come to rest. Both are allowed by default: a gap is a real place to stand, and the person may look at the time
 * before the record began. Set one to `false` and a handle cannot stop there: it snaps to the nearest edge that is allowed.
 */
export type TimeRestRules = {
  /** May a handle rest in time that was not observed? */
  readonly gaps?: boolean | undefined;
  /** May a handle rest before the record begins? */
  readonly beforeStart?: boolean | undefined;
};

/** Which handle of a comparison: the committed time (`value`) is A; `compareWith` is B. */
export type TimeEnd = 'value' | 'compareWith';
