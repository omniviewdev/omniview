import { clip } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import { nameText } from '../../../shell/connections/connectionName';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { labelOf } from '../../../shell/connections/labels';
import { refusalOf } from './refusal';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import { addListener, tellAll } from '../../../listen';
import type { Cards, CardTarget } from '../../../shell/organization/contracts';
import type { SaidCard } from '../../../shell/organization/types';
import { createUndo, undoAction } from './undo';

// The cards of the window's connections: whether one can be edited here, which one is open (`CardSheet.tsx`), the notice after a change with its Undo, and the favourites that a row's menu changes. Home, the menu of the connection and the palette ask this one part.

/** How much of a name a notice says: its sentence is one line. */
const NAME = 60;
/** So many cards are read at the same time. */
const AT_ONCE = 50;

export type CardsDeps = {
  readonly organization: Pick<OrganizationStore, 'getSnapshot' | 'card' | 'change' | 'undo'>;
  readonly store: Pick<ConnectionsStore, 'getSnapshot' | 'subscribe'>;
  readonly notify: NoticesStore['notify'];
};

export function createCards({ organization, store, notify }: CardsDeps): Cards {
  let open: CardTarget | undefined;
  let serial = 0;
  const listeners = new Set<() => void>();
  const show = (next: CardTarget | undefined): void => {
    open = next;
    tellAll(listeners);
  };

  const listed = (plugin: string, key: string) =>
    store.getSnapshot().connections.find((one) => one.plugin === plugin && one.key === key);
  /** What the person reads for it now; one that is not listed keeps `was`. */
  const calledNow = (plugin: string, key: string, was: string): string => {
    const connection = listed(plugin, key);
    return (connection === undefined ? undefined : nameText(labelOf(connection))) ?? was;
  };

  const where = (plugin: string): 'here' | 'app' | undefined => {
    const { phase, home } = organization.getSnapshot();
    return phase !== 'ready' || home === undefined
      ? undefined
      : home.keepers?.includes(plugin) === true
        ? 'app'
        : 'here';
  };

  const undoOf = createUndo(organization, notify);

  return {
    getSnapshot: () => open,
    subscribe: (listener) => addListener(listeners, listener),
    where,
    edit: (plugin, key) => {
      if (where(plugin) !== 'here') {
        return;
      }

      const { home } = organization.getSnapshot();
      const name = calledNow(
        plugin,
        key,
        nameText(home?.rows.find((row) => row.plugin === plugin && row.key === key)?.name) ??
          'Unnamed connection',
      );
      serial += 1;
      show({
        serial,
        plugin,
        key,
        name,
        follow: { subscribe: store.subscribe, name: () => calledNow(plugin, key, name) },
        app: home?.apps.find((app) => app.plugin === plugin)?.name ?? plugin,
      });
    },
    close: (closed) => {
      if (open?.serial === closed) {
        show(undefined);
      }
    },
    unsaved: ({ name, reason }) => {
      notify({
        key: `card:${crypto.randomUUID()}`,
        severity: 'error',
        title: "Couldn't save the details",
        detail: `${clip(name, NAME)}: ${reason}`,
        initiator: 'user',
      });
    },
    saved: (saved) => {
      const now = calledNow(saved.plugin, saved.key, saved.name);
      const name = clip(now, NAME);
      const { revision } = saved;
      notify({
        key: `card:${crypto.randomUUID()}`,
        severity: 'success',
        title: 'Details saved',
        detail: saved.final === true ? `${name}. This cannot be undone.` : name,
        initiator: 'user',
        actions:
          saved.final === true || revision === undefined
            ? undefined
            : [undoAction(undoOf(revision, name))],
      });
    },
    favourites: async (connections, on, left) => {
      const failed = (detail: string): false => {
        notify({
          severity: 'error',
          title: "Couldn't change favorites",
          detail,
          initiator: 'user',
        });
        return false;
      };

      const asked: Array<{ readonly at: string; readonly card: SaidCard }> = [];
      try {
        for (let from = 0; from < connections.length; from += AT_ONCE) {
          asked.push(
            ...(await Promise.all(
              connections
                .slice(from, from + AT_ONCE)
                .map(async ({ plugin, key }) => ({
                  at: `${plugin}/${key}`,
                  card: await organization.card(plugin, key),
                })),
            )),
          );
        }
      } catch (error) {
        return failed(refusalOf(error) ?? "The details can't be read now. Nothing was changed.");
      }

      try {
        const changed = asked.filter(({ card }) => card.favourite.set !== on);
        if (changed.length === 0) {
          return true;
        }

        const { conflicts, revision, final } = await organization.change({
          operation: crypto.randomUUID(),
          seen: Math.min(...changed.map(({ card }) => card.revision)),
          steps: changed.map(({ at, card }) => {
            const step = { at, field: 'favourite', was: card.favourite.revision };
            return on ? { do: 'set', ...step, value: true } : { do: 'clear', ...step };
          }),
        });
        if (conflicts !== undefined && conflicts.length > 0) {
          return failed('Another window changed them at the same time.');
        }

        // One star is seen where it was pressed. Several are told, with the way back, and so is one of which others were left out.
        if (connections.length > 1 || left !== undefined) {
          const some = `${String(changed.length)} ${changed.length === 1 ? 'connection' : 'connections'}`;
          notify({
            key: `card:${crypto.randomUUID()}`,
            severity: 'success',
            title: on ? `Added ${some} to favorites` : `Removed ${some} from favorites`,
            detail:
              [left, final === true ? 'This cannot be undone.' : undefined]
                .filter((one) => one !== undefined)
                .join(' ') || undefined,
            initiator: 'user',
            actions: final === true ? undefined : [undoAction(undoOf(revision, some))],
          });
        }

        return true;
      } catch (error) {
        return failed(refusalOf(error) ?? 'It is not known whether this was saved.');
      }
    },
  };
}
