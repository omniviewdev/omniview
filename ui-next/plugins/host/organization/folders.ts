import { clip } from '../../../shell';
import type { NoticesStore } from '../../../shell/core/notices';
import { refusalOf } from './refusal';
import type {
  ConnectionNamed,
  FolderAnswer,
  FolderNamed,
  Folders,
  OrganizationStore,
} from '../../../shell/organization/contracts';
import type { CardChange, CardResult, CardStep } from '../../../shell/organization/types';
import { createUndo, undoAction } from './undo';

// What a person does to the folders of the host: the change that it is sent, and the notice after it with its Undo. The host judges every change. What a sheet or the panel asks for has an answer, which they show; what a menu does tells a failure in a notice.

/** How much of the names a notice says: its title is one line. */
const CONNECTION = 36;
const FOLDER = 28;

export const NOT_KNOWN = 'It is not known whether this was saved.';

/** Why nothing was saved, in one sentence. */
export function whyNot(answer: Exclude<FolderAnswer, { kind: 'saved' }>): string {
  switch (answer.kind) {
    case 'refused':
      return answer.reason;
    case 'taken':
      return 'There is already a folder with this name.';
    case 'conflicts':
      return 'Another window changed it at the same time. Nothing was changed.';
    case 'unknown':
      return NOT_KNOWN;
  }
}

const at = ({ plugin, key }: Pick<ConnectionNamed, 'plugin' | 'key'>): string => `${plugin}/${key}`;
const folderName = (name: string): string => clip(name, FOLDER);
/** One connection is named, and several are counted. */
const what = (connections: readonly ConnectionNamed[]): string =>
  connections.length === 1 ? clip(connections[0].name, CONNECTION) : String(connections.length);

/** What was changed of a folder besides its name, in the words of its sheet. */
const PARTS: Readonly<Record<string, string>> = {
  colour: 'Color',
  icon: 'Icon',
  owner: 'Owner',
  note: 'Note',
};
const partsIn = (steps: readonly CardStep[]): string =>
  [
    ...new Set(
      steps.flatMap((step) =>
        step.do === 'putLink' || step.do === 'dropLink'
          ? ['Links']
          : (PARTS[step.field ?? ''] ?? []),
      ),
    ),
  ].join(', ');

/** How long a move waits for Home to say the one before it. */
const TOLD_MS = 3000;

/** What becomes of what was in a folder that is deleted. */
export function staysWords(count: number): string | undefined {
  return count === 0
    ? undefined
    : count === 1
      ? 'Its connection stays.'
      : `Its ${count.toLocaleString('en-US')} connections stay.`;
}

export function createFolders({
  organization,
  notify,
}: {
  readonly organization: Pick<
    OrganizationStore,
    'getSnapshot' | 'subscribe' | 'change' | 'undo' | 'folder' | 'followFolder'
  >;
  readonly notify: NoticesStore['notify'];
}): Folders {
  const undoOf = createUndo(organization, notify);
  /** Each notice is its own: two that fold into one would have one Undo for two changes. */
  const tell = (notice: Parameters<typeof notify>[0]): void => {
    notify({ key: `folder:${crypto.randomUUID()}`, initiator: 'user', ...notice });
  };

  const send = async (
    change: CardChange,
    saved: (result: CardResult) => void,
  ): Promise<FolderAnswer> => {
    let result: CardResult;
    try {
      result = await organization.change(change);
    } catch (error) {
      const reason = refusalOf(error);
      return reason === undefined
        ? { kind: 'unknown', again: async () => send(change, saved) }
        : { kind: 'refused', reason };
    }

    const conflicts = result.conflicts ?? [];
    const taken = conflicts.find((conflict) => conflict.taken !== undefined)?.taken;
    if (taken !== undefined) {
      return { kind: 'taken', folder: taken };
    }

    if (conflicts.length > 0) {
      return { kind: 'conflicts', conflicts };
    }

    saved(result);
    return { kind: 'saved' };
  };

  const make = async (
    steps: readonly CardStep[],
    saved: (result: CardResult) => void = () => undefined,
  ): Promise<FolderAnswer> =>
    send(
      {
        operation: crypto.randomUUID(),
        seen: organization.getSnapshot().home?.revision ?? 0,
        steps,
      },
      saved,
    );

  /** What a folder is called now: another window may have renamed it since a sheet or a menu showed it. */
  const nowOf = ({ key, name }: { readonly key: string; readonly name: string }): string =>
    folderName(
      organization.getSnapshot().home?.folders.find((folder) => folder.key === key)?.name ?? name,
    );

  /** Tells what was done to a folder, with the way back. */
  const done =
    (
      title: (folder: string, count: number | undefined) => string,
      folder: Pick<FolderNamed, 'key' | 'name'>,
      ...details: ReadonlyArray<string | undefined>
    ) =>
    ({ revision, final, count }: CardResult): void => {
      const name = nowOf(folder);
      tell({
        severity: 'success',
        title: title(name, count),
        detail:
          [...details, final === true ? 'This cannot be undone.' : undefined]
            .filter((one) => one !== undefined)
            .join(' ') || undefined,
        actions: final === true ? undefined : [undoAction(undoOf(revision, name))],
      });
    };

  /** Another window did it before: it is said, and there is nothing to undo. */
  const orNothing =
    (
      detail: (folder: string) => string,
      folder: Pick<FolderNamed, 'key' | 'name'>,
      saved: (result: CardResult) => void,
    ) =>
    (result: CardResult): void => {
      if (result.nothing === true) {
        tell({ severity: 'info', title: 'Nothing changed', detail: detail(nowOf(folder)) });
      } else {
        saved(result);
      }
    };

  /** Does what a menu asked for, and tells why it could not. */
  const doing = async (title: string, asked: () => Promise<FolderAnswer>): Promise<boolean> => {
    const answer = await asked();
    if (answer.kind === 'saved') {
      return true;
    }

    tell({
      severity: 'error',
      title: `Couldn't ${title}`,
      detail: whyNot(answer),
      actions:
        answer.kind === 'unknown'
          ? [undoAction(async () => doing(title, answer.again), 'Try again')]
          : undefined,
    });
    return false;
  };

  /** An app that keeps folders of its own does not show this one: it is said with its first connection in it. */
  const notShown = (
    folder: string,
    connections: readonly ConnectionNamed[],
  ): string | undefined => {
    const { home } = organization.getSnapshot();
    const inside = home?.folders.find(({ key }) => key === folder)?.rows ?? [];
    const first = connections.find(
      ({ plugin }) =>
        home?.keepers?.includes(plugin) === true &&
        !inside.some((row) => home.rows[row]?.plugin === plugin),
    );
    return first === undefined
      ? undefined
      : `${home?.apps.find(({ plugin }) => plugin === first.plugin)?.name ?? first.plugin} does not show this folder.`;
  };

  const alreadyIn = (connections: readonly ConnectionNamed[], name: string): string =>
    `${connections.length === 1 ? `${what(connections)} is` : `All ${what(connections)} are`} already in ${name}.`;

  const added = (
    folder: Pick<FolderNamed, 'key' | 'name'>,
    connections: readonly ConnectionNamed[],
  ) =>
    orNothing(
      (name) => alreadyIn(connections, name),
      folder,
      done(
        // Another window may have put some of them there before.
        (name, count = connections.length) =>
          `Added ${connections.length === 1 ? what(connections) : String(count)} to ${name}`,
        folder,
        notShown(folder.key, connections),
      ),
    );

  const members = (folder: string, connections: readonly ConnectionNamed[]): CardStep[] =>
    connections.map((connection) => ({ do: 'addMember', group: folder, at: at(connection) }));

  const dropped = (folder: string, connections: readonly ConnectionNamed[]): CardStep[] =>
    connections.map((connection) => ({ do: 'dropMember', group: folder, at: at(connection) }));

  const transferred = (
    from: FolderNamed,
    to: Pick<FolderNamed, 'key' | 'name'>,
    connections: readonly ConnectionNamed[],
  ) =>
    orNothing(
      (name) => alreadyIn(connections, name),
      to,
      done(
        (name) => `Moved ${what(connections)} from ${nowOf(from)} to ${name}`,
        to,
        notShown(to.key, connections),
      ),
    );

  /** Waits until Home is of this revision, or is not told any more. */
  const isTold = async (revision: number): Promise<void> =>
    new Promise((resolve) => {
      let stop: (() => void) | undefined;
      const look = (): void => {
        const { phase, home } = organization.getSnapshot();
        if (phase !== 'ready' || (home?.revision ?? 0) >= revision) {
          end();
        }
      };

      const end = (): void => {
        clearTimeout(timer);
        stop?.();
        resolve();
      };

      const timer = setTimeout(end, TOLD_MS);
      stop = organization.subscribe(look);
      look();
    });

  /** The change, which says which of the folders is gone where the host refuses it for that. */
  const named = async (
    folders: readonly FolderNamed[],
    steps: readonly CardStep[],
    saved: (result: CardResult) => void,
  ): Promise<FolderAnswer> => {
    const answer = await make(steps, saved);
    const there = organization.getSnapshot().home?.folders;
    const gone =
      answer.kind === 'refused' && there !== undefined
        ? folders.find(({ key }) => !there.some((folder) => folder.key === key))
        : undefined;
    return gone === undefined
      ? answer
      : { kind: 'refused', reason: `${folderName(gone.name)} is not there any more.` };
  };

  /** Moves what is still in the first folder: another window may have taken some out since they were chosen. */
  const moving = async (
    from: FolderNamed,
    to: FolderNamed,
    connections: readonly ConnectionNamed[],
    before: readonly CardStep[],
  ): Promise<FolderAnswer> => {
    if (from.key === to.key) {
      // Another window gave it the name that they were to go to. In and out of one folder would be out of it.
      tell({
        severity: 'info',
        title: 'Nothing changed',
        detail: alreadyIn(connections, nowOf(from)),
      });
      return { kind: 'saved' };
    }

    const { home } = organization.getSnapshot();
    const folder = home?.folders.find(({ key }) => key === from.key);
    const inside = new Set(folder?.rows.map((row) => at(home!.rows[row])));
    const still = connections.filter((connection) => inside.has(at(connection)));
    if (still.length === 0) {
      tell({
        severity: 'info',
        title: 'Nothing changed',
        detail:
          folder === undefined
            ? `${folderName(from.name)} is not there any more.`
            : `${connections.length === 1 ? `${what(connections)} is not` : 'None of them is'} in ${nowOf(from)} any more.`,
      });
      return { kind: 'saved' };
    }

    return named(
      [from, ...(before.length > 0 ? [] : [to])],
      [...before, ...members(to.key, still), ...dropped(from.key, still)],
      transferred(from, to, still),
    );
  };

  /** The last move that was asked for. */
  let moved: Promise<unknown> = Promise.resolve();
  const move = async (
    { key, name }: FolderNamed,
    by: -1 | 1,
  ): Promise<{ readonly isDone: boolean; readonly revision: number }> => {
    const folders = organization.getSnapshot().home?.folders ?? [];
    const self = folders.find((folder) => folder.key === key);
    const beside = folders.filter(
      (folder) => folder.keeper === undefined && folder.parent === self?.parent,
    );
    const to = beside.findIndex((folder) => folder.key === key) + by;
    const other = beside[to];
    let revision = 0;
    if (self === undefined || other === undefined) {
      return { isDone: false, revision };
    }

    const isDone = await doing(`move ${folderName(name)}`, async () =>
      make(
        [{ do: 'move', group: key, beside: other.key, value: by < 0 ? 'before' : 'after' }],
        orNothing(
          (called) => `${called} was not moved.`,
          { key, name },
          (result) => {
            ({ revision } = result);
            done(
              (called) => `Moved ${called}`,
              { key, name },
              `Position ${String(to + 1)} of ${String(beside.length)}`,
            )(result);
          },
        ),
      ),
    );
    return { isDone, revision };
  };

  return {
    follow: organization.followFolder,
    card: organization.folder,
    add: async (folder, connections) =>
      named([folder], members(folder.key, connections), added(folder, connections)),
    transfer: async (from, to, connections) => moving(from, to, connections, []),
    create: async (name, connections, from) => {
      const group = `g_${crypto.randomUUID()}`;
      const made: CardStep = { do: 'createGroup', group, value: { name, folder: true } };
      return from === undefined
        ? make(
            [made, ...members(group, connections)],
            connections.length === 0
              ? done((called) => `Created ${called}`, { key: group, name })
              : added({ key: group, name }, connections),
          )
        : moving(from, { key: group, name }, connections, [made]);
    },
    save: async (folder, steps) => {
      const next = steps.find((step) => step.do === 'set' && step.field === 'name')?.value;
      const was = nowOf(folder);
      const parts = partsIn(steps);
      return make(
        steps,
        orNothing(
          (name) => `${name} was so before.`,
          folder,
          done(
            (name) =>
              typeof next === 'string'
                ? `Renamed ${was} to ${folderName(next)}`
                : `Changed ${name}`,
            folder,
            typeof next === 'string' && parts !== ''
              ? `Also changed: ${parts}`
              : parts || undefined,
          ),
        ),
      );
    },
    put: async (connection, to, { from, beside }) => {
      const moves = from?.key !== to.key;
      const member = { group: to.key, at: at(connection) };
      return doing(`move ${what([connection])} to ${nowOf(to)}`, async () =>
        make(
          [
            ...(moves ? [{ do: 'addMember' as const, ...member }] : []),
            ...(beside === undefined
              ? []
              : [
                  {
                    do: 'move' as const,
                    ...member,
                    besideAt: at(beside.connection),
                    value: beside.side,
                  },
                ]),
            ...(moves && from !== undefined
              ? [{ do: 'dropMember' as const, group: from.key, at: at(connection) }]
              : []),
          ],
          // Another order in the same folder is seen where it was made.
          moves
            ? done(
                (name) => `Moved ${what([connection])} to ${name}`,
                to,
                notShown(to.key, [connection]),
              )
            : undefined,
        ),
      );
    },
    remove: async (folder, connections) => {
      const said = (name: string, count = connections.length): string =>
        `${connections.length === 1 ? what(connections) : String(count)} from ${name}`;
      return doing(`remove ${said(nowOf(folder))}`, async () =>
        make(
          dropped(folder.key, connections),
          orNothing(
            (name) =>
              connections.length === 1
                ? `${what(connections)} is not in ${name}.`
                : `None of the ${what(connections)} is in ${name}.`,
            folder,
            done((name, count) => `Removed ${said(name, count)}`, folder),
          ),
        ),
      );
    },
    drop: async ({ key, name, count, inside }) =>
      doing(`delete ${folderName(name)}`, async () =>
        make(
          [{ do: 'deleteGroup', group: key }],
          done(
            (called) => `Deleted ${called}`,
            { key, name },
            staysWords(count),
            inside === 0
              ? undefined
              : `${String(inside)} ${inside === 1 ? 'folder' : 'folders'} in it moved up.`,
          ),
        ),
      ),
    move: async (folder, by) => {
      const next = moved.then(async () => move(folder, by));
      moved = next.then(async ({ revision }) => isTold(revision));
      return (await next).isDone;
    },
    undo: async (revision, of) => undoOf(revision, of)(),
    unsaved: (name, reason) => {
      tell({
        severity: 'error',
        title: "Couldn't save the folder",
        detail: `${folderName(name)}: ${reason}`,
      });
    },
    undeleted: (name) => {
      tell({
        severity: 'error',
        title: `Couldn't delete ${folderName(name)}`,
        detail: "It can't be read now. Nothing was deleted.",
      });
    },
    unloaded: () => {
      tell({ severity: 'error', title: "Couldn't open the folder", detail: 'Try again.' });
    },
  };
}
