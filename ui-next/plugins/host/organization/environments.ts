import type { EnvironmentSource, OrganizationStore } from '../../../shell/organization/contracts';
import type { Environment, SaidCard, SaidRow } from '../../../shell/organization/types';
import { NOT_READ, sameEnvironment, UNKNOWN } from '../../../shell/doubt';
import { tellAll } from '../../../listen';

/** How long a place that only shows a connection waits for an answer before it says that there is none. */
const PATIENCE_MS = 1000;

type Followed = {
  /** The host cannot say the card now, or did not answer in time. */
  failed: boolean;
  card?: SaidCard | undefined;
  said: Environment | undefined;
  readonly listeners: Set<() => void>;
  readonly stop: () => void;
};

/** The environment as a card and a row of Home say it of a connection. */
export function environmentOf({
  word,
  whole,
  production,
  doubt,
  unread,
}: Pick<SaidRow, 'word' | 'whole' | 'production' | 'doubt' | 'unread'>): Environment | undefined {
  return word === undefined
    ? unread === true
      ? UNKNOWN
      : undefined
    : {
        word,
        ...(whole === undefined ? {} : { whole }),
        production,
        doubt: unread === true ? 'unread' : doubt,
      };
}

/** What the card says. Until there is one, nobody can say whether it is marked. */
function read({ card, failed }: Pick<Followed, 'card' | 'failed'>): Environment | undefined {
  if (card === undefined) {
    return UNKNOWN;
  }

  const { environment } = card;
  const word = card.words.find((one) => one.id === environment.value);
  const says =
    card.kept === true
      ? (card.says ?? { unread: true })
      : environment.set
        ? {
            word: word?.label ?? UNKNOWN.word,
            production: word?.production,
            doubt: environment.doubt,
          }
        : {};
  return environmentOf(failed ? { ...says, unread: true } : says);
}

/** The environments of the connections that somebody draws, each from its card, which is followed while it is drawn. */
export function createEnvironments(
  organization: Pick<OrganizationStore, 'followCard'>,
): EnvironmentSource {
  const followed = new Map<string, Followed>();
  const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

  return {
    of: (plugin, key) => {
      const one = followed.get(idOf(plugin, key));
      return one === undefined ? NOT_READ : one.said;
    },
    follow: (plugin, key, listener) => {
      const id = idOf(plugin, key);
      let one = followed.get(id);
      if (one === undefined) {
        const made: Followed = {
          failed: false,
          said: NOT_READ,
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
          if (
            followed.get(id) === made &&
            (made.said === NOT_READ || !sameEnvironment(made.said, next))
          ) {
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
