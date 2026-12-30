import { MissingValue, PendingValue } from '@omniviewdev/kit';

/** A value that does not apply: the muted dash, named "Not applicable" for assistive technology. */
export const NotApplicable = () => <MissingValue />;

/** The name says what is missing; the dash is all that is drawn, never the words. */
export const Named = () => <MissingValue name="No value" />;

/** Unknown evidence: still the dash, with its reason in the accessible name, so it is reachable without a hover. */
export const WithReason = () => (
  <MissingValue name="Not available" reason="The source has not reported it yet" />
);

/** Nobody knows: a muted question mark, never the dash, so that it is not read as "there is none". */
export const NotKnown = () => <MissingValue state="unknown" reason="Resource history is off" />;

/** It is not told to this view: a muted lock. */
export const NotShared = () => <MissingValue state="refused" />;

/** The person has no access to it. */
export const NoAccess = () => <MissingValue state="forbidden" />;

/** A value on its way: the still placeholder bar, after 250 ms. */
export const Pending = () => <PendingValue />;
