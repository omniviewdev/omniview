import type { EnvironmentSource, OrganizationStore } from '../../../shell/organization/contracts';
import type { Environment, SaidCard, SaidRow } from '../../../shell/organization/types';
import { tellAll } from '../../../listen';

type Followed = {
  /** The host cannot say the card now, or did not answer in time. */
  failed: boolean;
  card?: SaidCard | undefined;
  said?: Environment | undefined;
  readonly listeners: Set<() => void>;
  readonly stop: () => void;
};

export const sameEnvironment = (a: Environment | undefined, b: Environment | undefined): boolean =>
  a?.word === b?.word && a?.production === b?.production && a?.doubt === b?.doubt;

/** What is said where nobody can read whether a connection is marked: as Home says it of a word that is not there. */
const UNKNOWN: Environment = { word: 'Not known here', production: undefined, doubt: 'unread' };
/** How long an answer may take before the connection is one of which nothing is known. */
const PATIENCE_MS = 1000;

/** The environment as a card and a row of Home say it of a connection. */
export function environmentOf({
  word,
  production,
  doubt,
  unread,
}: Pick<SaidRow, 'word' | 'production' | 'doubt' | 'unread'>): Environment | undefined {
  return word === undefined
    ? unread === true
      ? UNKNOWN
      : undefined
    : { word, production, doubt: unread === true ? 'unread' : doubt };
}

function read({ card, failed }: Followed): Environment | undefined {
  if (card === undefined) {
    return failed ? UNKNOWN : undefined;
  }

  if (card.kept === true) {
    const says = card.says ?? { unread: true };
    return environmentOf(failed ? { ...says, unread: true } : says);
  }

  const { environment } = card;
  const word = environment.set ? card.words.find((one) => one.id === environment.value) : undefined;
  if (word === undefined) {
    return failed ? UNKNOWN : undefined;
  }

  return {
    word: word.label,
    production: word.production,
    doubt: failed ? 'unread' : environment.doubt,
  };
}

/** The environments of the connections that somebody draws, each from its card, which is followed while it is drawn. */
export function createEnvironments(
  organization: Pick<OrganizationStore, 'followCard'>,
): EnvironmentSource {
  const followed = new Map<string, Followed>();
  const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

  return {
    of: (plugin, key) => followed.get(idOf(plugin, key))?.said,
    follow: (plugin, key, listener) => {
      const id = idOf(plugin, key);
      let one = followed.get(id);
      if (one === undefined) {
        const made: Followed = {
          failed: false,
          listeners: new Set(),
          stop: () => {
            clearTimeout(late);
            stop();
          },
        };
        const told = (card: SaidCard | undefined) => {
          clearTimeout(late);
          // What was told stays when the host cannot say it any more, with its doubt: a mark of production does not go by itself.
          made.card = card ?? made.card;
          made.failed = card === undefined;
          const next = read(made);
          if (followed.get(id) === made && !sameEnvironment(made.said, next)) {
            made.said = next;
            tellAll(made.listeners);
          }
        };
        const late = setTimeout(told, PATIENCE_MS, undefined);
        followed.set(id, made);
        const stop = organization.followCard(plugin, key, told);
        one = made;
      }

      const mine = one;
      const tell = () => {
        listener();
      };

      mine.listeners.add(tell);
      return () => {
        mine.listeners.delete(tell);
        if (mine.listeners.size === 0 && followed.get(id) === mine) {
          followed.delete(id);
          mine.stop();
        }
      };
    },
  };
}
