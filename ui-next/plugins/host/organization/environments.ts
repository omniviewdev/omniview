import type { EnvironmentSource, OrganizationStore } from '../../../shell/organization/contracts';
import type { Environment, SaidCard } from '../../../shell/organization/types';
import { tellAll } from '../../../listen';

type Followed = {
  card?: SaidCard | undefined;
  said?: Environment | undefined;
  readonly listeners: Set<() => void>;
  readonly stop: () => void;
};

const same = (a: Environment | undefined, b: Environment | undefined): boolean =>
  a?.word === b?.word && a?.production === b?.production && a?.doubt === b?.doubt;

/**
 * The environments of the connections that somebody draws, each from its card, which is followed while it is drawn. Of a card that its plugin keeps the host says the word on Home alone.
 */
export function createEnvironments(
  organization: Pick<OrganizationStore, 'followCard' | 'getSnapshot' | 'subscribe'>,
): EnvironmentSource {
  const followed = new Map<string, Followed>();
  const idOf = (plugin: string, key: string): string => JSON.stringify([plugin, key]);

  const read = (plugin: string, key: string, card: SaidCard | undefined) => {
    if (card === undefined) {
      return undefined;
    }

    if (card.kept === true) {
      const row = organization
        .getSnapshot()
        .home?.rows.find((one) => one.plugin === plugin && one.key === key);
      return row?.word === undefined
        ? undefined
        : { word: row.word, production: row.production, doubt: row.doubt };
    }

    const { environment } = card;
    const word = environment.set
      ? card.words.find((one) => one.id === environment.value)
      : undefined;
    return word && { word: word.label, production: word.production, doubt: environment.doubt };
  };

  return {
    of: (plugin, key) => followed.get(idOf(plugin, key))?.said,
    follow: (plugin, key, listener) => {
      const id = idOf(plugin, key);
      const settle = () => {
        const one = followed.get(id);
        const next = read(plugin, key, one?.card);
        if (one !== undefined && !same(one.said, next)) {
          one.said = next;
          tellAll(one.listeners);
        }
      };

      let one = followed.get(id);
      if (one === undefined) {
        const stops: Array<() => void> = [];
        one = {
          listeners: new Set(),
          stop: () => {
            for (const stop of stops) {
              stop();
            }
          },
        };
        followed.set(id, one);
        const made = one;
        stops.push(
          organization.subscribe(settle),
          organization.followCard(plugin, key, (card) => {
            // What was told stays when the host cannot say it any more: a mark of production does not go by itself.
            if (card !== undefined && followed.get(id) === made) {
              made.card = card;
              settle();
            }
          }),
        );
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
