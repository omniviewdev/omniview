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

/**
 * Whether nobody can say what the environment of a connection is: it cannot be read, was not read so far, or has a word that is not there. Whoever counts, sorts or searches by the environment asks this, so that such a one is never taken for one that nobody marked. One that was marked and
 * may not hold is known, with its doubt.
 */
export const isUnknown = (environment: Environment | undefined): boolean =>
  environment !== undefined &&
  (environment.doubt === 'unread' || environment.word === UNKNOWN.word);

/** The word by which an environment is found and compared: whole, however much of it there is room for. */
export const wholeWord = (environment: Environment | undefined): string | undefined =>
  environment?.whole ?? environment?.word;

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
  /** The same with all of a word that is cut. */
  readonly whole: string | undefined;
};

/** Everything but what is certainly harmless is said: nobody marked the connection, or its word is known, holds and is not production. */
export function saidOf(environment: Environment | undefined): Said | undefined {
  if (
    environment === undefined ||
    (environment.production === false && environment.doubt === undefined)
  ) {
    return undefined;
  }

  const { word, doubt, whole } = environment;
  const asked = (text: string): string =>
    doubt === undefined || word === UNKNOWN.word ? text : `${text}?`;
  return {
    word: asked(word),
    doubt: doubt === undefined ? undefined : doubt === 'unread' ? UNREAD : DOUBT,
    whole: whole && asked(whole),
  };
}

/** What to point at the word of an environment tells, where the word may not hold or is cut. */
export const doubtTip = ({ word, doubt, whole }: Said) =>
  doubt === undefined && whole === undefined
    ? {}
    : tip([whole ?? word, doubt].filter(Boolean).join('\n'));

export const sameEnvironment = (a: Environment | undefined, b: Environment | undefined): boolean =>
  a?.word === b?.word &&
  a?.whole === b?.whole &&
  a?.production === b?.production &&
  a?.doubt === b?.doubt;
