import { clip } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import { nameText } from '../../../shell/connections/connectionName';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import { labelOf } from '../../../shell/connections/labels';
import { refusalOf } from './refusal';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import { addListener } from '../../../listen';
import type { Cards, CardTarget, SavedCard } from '../../../shell/organization/contracts';

// The cards of the window's connections: whether one can be edited here, which one is open (`CardSheet.tsx`), the notice after a change with its Undo, and the favourites that a row's menu changes. Home, the menu of the connection and the palette ask this one part.

/** How much of a name a notice says: its sentence is one line. */
const NAME = 60;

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
    for (const listener of [...listeners]) {
      listener();
    }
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

  /** Undoes once: a second try is the same operation, so that one that was made is not refused. */
  const undoOf = (saved: SavedCard) => {
    const operation = crypto.randomUUID();
    const detail = clip(saved.name, NAME);
    // Each notice is its own: two that fold into one would have one Undo for two changes.
    const tell = (notice: Parameters<typeof notify>[0]): void => {
      notify({ key: `card:${crypto.randomUUID()}`, initiator: 'user', ...notice });
    };

    // It stays offered: what is in its way may be undone too.
    const failed = (title: string, reason: string): void => {
      tell({
        severity: 'error',
        title,
        detail: reason,
        actions: [
          {
            id: 'undo',
            label: 'Try again',
            run: () => {
              void undo();
            },
          },
        ],
      });
    };

    const undo = async (): Promise<void> => {
      const { revision } = saved;
      try {
        if (revision !== undefined) {
          await organization.undo(operation, revision);
        }
      } catch (error) {
        failed(
          "Couldn't undo",
          refusalOf(error) ?? `It is not known whether ${detail} was changed back.`,
        );
        return;
      }

      tell({ severity: 'info', title: 'Change undone', detail });
    };

    return undo;
  };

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
      const undo = undoOf({ ...saved, name: now });
      notify({
        key: `card:${crypto.randomUUID()}`,
        severity: 'success',
        title: 'Details saved',
        detail: saved.final === true ? `${name}. This cannot be undone.` : name,
        initiator: 'user',
        actions:
          saved.final === true
            ? undefined
            : [
                {
                  id: 'undo',
                  label: 'Undo',
                  run: () => {
                    void undo();
                  },
                },
              ],
      });
    },
    favourite: async (plugin, key, on) => {
      const failed = (detail: string): false => {
        notify({
          severity: 'error',
          title: "Couldn't change favorites",
          detail,
          initiator: 'user',
        });
        return false;
      };

      try {
        const { favourite, revision } = await organization.card(plugin, key);
        if (favourite.set === on) {
          return true;
        }

        const step = { at: `${plugin}/${key}`, field: 'favourite', was: favourite.revision };
        const { conflicts } = await organization.change({
          operation: crypto.randomUUID(),
          seen: revision,
          steps: [on ? { do: 'set', ...step, value: true } : { do: 'clear', ...step }],
        });
        return (
          conflicts === undefined ||
          conflicts.length === 0 ||
          failed('Another window changed them at the same time.')
        );
      } catch (error) {
        return failed(refusalOf(error) ?? 'It is not known whether this was saved.');
      }
    },
  };
}
