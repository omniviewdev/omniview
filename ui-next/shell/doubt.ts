import { tip } from '@omniviewdev/kit';
import type { Environment } from './organization/types';

// What is said of the environment of a connection, for Home, the panel, every question and the host's own window. The system's own dialog has the same rule and words in Go (`access.ConnectionEnvironment.Said`).

/** Where nobody can read whether a connection is marked, or it has a word that is not there. */
export const UNKNOWN: Environment = {
  word: 'Not known here',
  production: undefined,
  doubt: 'unread',
};

/** The same until the first answer. A question says it, as a button can be pressed there; a place that only shows the connection says nothing so far (`shownOf`). */
export const NOT_READ: Environment = { ...UNKNOWN };

/** What a place that only shows a connection says of it. */
export const shownOf = (environment: Environment | undefined): Environment | undefined =>
  environment === NOT_READ ? undefined : environment;

const DOUBT = 'May be another system now';
const UNREAD = 'Cannot be read now';

export type Said = {
  /** The word, with a question mark where it may not hold. */
  readonly word: string;
  /** Why it may not hold. */
  readonly doubt: string | undefined;
};

/** Everything but what is certainly harmless is said: nobody marked the connection, or its word is known, holds and is not production. */
export function saidOf(environment: Environment | undefined): Said | undefined {
  if (
    environment === undefined ||
    (environment.production === false && environment.doubt === undefined)
  ) {
    return undefined;
  }

  const { word, doubt } = environment;
  return {
    word: doubt === undefined || word === UNKNOWN.word ? word : `${word}?`,
    doubt: doubt === undefined ? undefined : doubt === 'unread' ? UNREAD : DOUBT,
  };
}

/** What to point at the word of an environment tells, where the word may not hold. */
export const doubtTip = ({ word, doubt }: Said) =>
  doubt === undefined ? {} : tip(`${word}\n${doubt}`);

export const sameEnvironment = (a: Environment | undefined, b: Environment | undefined): boolean =>
  a?.word === b?.word && a?.production === b?.production && a?.doubt === b?.doubt;
