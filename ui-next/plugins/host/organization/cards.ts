import { clip } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import { nameText } from '../connections/connectionName';
import type { ConnectionsStore } from '../connections';
import { labelOf } from '../connections/labels';
import { refusalOf } from './refusal';
import type { OrganizationStore } from './store';

// The cards of the window's connections: whether one can be edited here, which one is open (`CardSheet.tsx`), the notice after a change with its Undo, and the favourites that a row's menu changes. Home, the menu of the connection and the palette ask this one part.

/** How much of a name a notice says: its sentence is one line. */
const NAME = 60;

/** The card that is open. */
export type CardTarget = {
  /** Two openings are two sheets. */
  readonly serial: number;
  readonly plugin: string;
  readonly key: string;
  /** What the person reads for the connection, and for its app. */
  readonly name: string;
  readonly app: string;
  /** The name it has by now: another window may rename it while the sheet is open. */
  readonly follow?:
    | { readonly subscribe: (listener: () => void) => () => void; readonly name: () => string }
    | undefined;
};

/** What was saved. */
export type SavedCard = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
  readonly revision?: number | undefined;
  readonly final?: boolean | undefined;
};

/** What was not saved after its sheet was closed, and why. */
export type UnsavedCard = { readonly name: string; readonly reason: string };

export type Cards = {
  readonly getSnapshot: () => CardTarget | undefined;
  readonly subscribe: (listener: () => void) => () => void;
  /** Where the card of a connection of the plugin is edited: here, or in the app, which keeps it. Nothing until the host has said it. */
  readonly where: (plugin: string) => 'here' | 'app' | undefined;
  readonly edit: (plugin: string, key: string) => void;
  /** Closes the sheet of that serial, and no other: an answer that is late may come when another one is open. */
  readonly close: (serial: number) => void;
  readonly saved: (card: SavedCard) => void;
  readonly unsaved: (card: UnsavedCard) => void;
  /** Whether it was done. Why not is in a notice. */
  readonly favourite: (plugin: string, key: string, on: boolean) => Promise<boolean>;
};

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
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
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
