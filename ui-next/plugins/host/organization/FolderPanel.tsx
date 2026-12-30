import {
  Button,
  FormActions,
  Notice,
  PluginIcon,
  RovingGroup,
  SearchField,
  Sheet,
  Stack,
  Status,
  Text,
} from '@omniviewdev/kit';
import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { clip } from '../../../shell';
import { FOLDER_TONES } from '../home/homeRows';
import type { HomeConnectionRow, HomeFolder } from '../home/Home';
import { alsoKept, folded, folderNamed, takenWords } from './folderNames';
import type { FolderAnswer, FolderNamed, Folders } from '../../../shell/organization/contracts';
import { whyNot } from './folders';
import styles from './FolderPanel.module.css';
import { useSaving } from './useSaving';

// The panel that puts connections into a folder, or moves them there from another: a field that finds one or names a new one, and the folders under it. Those that an app keeps are there too, so that nobody makes a second one without seeing the first.

const NAME = 48;

type Line = {
  readonly id: string;
  readonly name: string;
  readonly folder?: HomeFolder | undefined;
  /** Why it cannot be chosen. */
  readonly why?: string | undefined;
  /** What tells it from another of its name. */
  readonly beside?: string | undefined;
};

/** After so long a change is said to be under way. */
const LONG_MS = 500;

export type FolderPanelProps = {
  readonly connections: readonly HomeConnectionRow[];
  /** The folder that they are taken out of. */
  readonly from?: HomeFolder | undefined;
  /** How many of them the person does not see now. */
  readonly unseen?: number | undefined;
  readonly folders: readonly HomeFolder[];
  readonly actions: Pick<Folders, 'add' | 'create' | 'transfer' | 'unsaved'>;
  readonly onClose: () => void;
};

export function FolderPanel({
  connections,
  from,
  unseen = 0,
  folders,
  actions,
  onClose,
}: FolderPanelProps) {
  const count = connections.length;
  const only = count === 1 ? connections[0] : undefined;
  const called =
    only?.name ??
    `${clip(connections[0].name, NAME)} and ${(count - 1).toLocaleString('en-US')} more`;
  const put = async (folder: FolderNamed): Promise<FolderAnswer> =>
    from === undefined
      ? actions.add(folder, connections)
      : actions.transfer(from, folder, connections);
  const [query, setQuery] = useState('');
  const { busy, answer, forget, save, close, question } = useSaving({
    name: called,
    // What is typed here looks for a folder: nothing is lost with it.
    isDirty: false,
    actions,
    onClose,
  });
  const list = useRef<HTMLDivElement>(null);
  /** The line that was pressed, and whether its change takes long. */
  const [pressed, setPressed] = useState<string>();
  const [isLong, setIsLong] = useState(false);
  useEffect(() => {
    if (!busy) {
      return undefined;
    }

    const timer = setTimeout(() => {
      setIsLong(true);
    }, LONG_MS);
    return () => {
      clearTimeout(timer);
      setIsLong(false);
    };
  }, [busy]);

  const name = query.trim();
  const lines: Line[] = folders
    .filter((folder) => folded(folder.name).includes(folded(name)))
    .map((folder) => {
      const above = folders.find(({ key }) => key === folder.parent);
      const inside = connections.filter(({ id }) =>
        folder.rows.some((row) => row.id === id),
      ).length;
      return {
        id: folder.key,
        name: folder.name,
        folder,
        why:
          folder.keeper !== undefined
            ? `Kept in ${folder.keeper.name}`
            : (from === undefined ? inside === count : folder.key === from.key)
              ? `Already in ${folder.name}`
              : undefined,
        beside:
          [
            above && `In ${above.name}`,
            inside > 0 ? `${String(inside)} of ${String(count)}` : undefined,
          ]
            .filter((one) => one !== undefined)
            .join(' · ') || undefined,
      };
    });
  // A folder of a name that another one has can stand in a third one, and not beside it.
  const { folder: exact, isTaken } = folderNamed(folders, name);
  if (name !== '' && !isTaken) {
    lines.push({ id: '', name: `New folder "${clip(name, NAME)}"` });
  }

  // What Enter in the field takes: the folder of exactly that name, or else a new one. Another one that only holds what is typed is for the arrows and the pointer.
  const meant = name === '' ? undefined : lines.find(({ id }) => id === (exact?.key ?? ''));
  const marked = meant?.why === undefined ? meant : undefined;
  const fixed = busy || answer?.kind === 'unknown';
  const take = (line: Line | undefined): void => {
    if (line === undefined || line.why !== undefined || fixed) {
      return;
    }

    const { folder } = line;
    setPressed(line.id);
    void save(async () =>
      folder === undefined ? actions.create(name, connections, from) : put(folder),
    );
  };

  /** Up and Down go between the field and the lines, and Enter in the field takes the marked line. */
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>): void => {
    if (event.nativeEvent.isComposing || event.target instanceof HTMLButtonElement) {
      return;
    }

    if (event.key === 'ArrowDown') {
      event.preventDefault();
      list.current?.querySelector('button')?.focus();
    } else if (event.key === 'Enter' && !event.repeat) {
      event.preventDefault();
      take(marked);
    }
  };

  const underWay = `${from === undefined ? 'Adding' : 'Moving'} ${only === undefined ? `${count.toLocaleString('en-US')} connections` : clip(only.name, NAME)}…`;
  const taken: FolderNamed | undefined =
    answer?.kind === 'taken'
      ? { key: answer.folder, name: folders.find(({ key }) => key === answer.folder)?.name ?? name }
      : undefined;
  const kept = name !== '' && exact === undefined ? alsoKept(folders, name) : undefined;
  return (
    <>
      <Sheet
        title={from === undefined ? 'Add to folder' : 'Move to folder'}
        icon="folder"
        size="narrow"
        meta={unseen === 0 ? called : `${called}, ${unseen.toLocaleString('en-US')} not shown now`}
        identity={only?.identity}
        holdTop
        onClose={close}
        footer={
          <FormActions
            cancel={{ label: 'Cancel', onSelect: close }}
            lead={
              <span role="alert">
                {answer === undefined || taken !== undefined ? null : (
                  <Status role="error" motion="still">
                    {whyNot(answer)}
                  </Status>
                )}
              </span>
            }
            primary={
              answer?.kind === 'unknown'
                ? {
                    label: 'Try again',
                    busy,
                    onSelect: () => {
                      void save(answer.again);
                    },
                  }
                : undefined
            }
          />
        }
      >
        <Stack gap={8}>
          <div role="presentation" onKeyDown={onKeyDown}>
            <SearchField
              label="Find or name a folder"
              value={query}
              onValueChange={(next) => {
                forget();
                setQuery(next);
              }}
            />
          </div>
          {taken === undefined ? null : (
            <Notice
              tone="warning"
              live="alert"
              actions={
                <Button
                  size="compact"
                  busy={busy}
                  onClick={() => {
                    void save(async () => put(taken));
                  }}
                >
                  {from === undefined ? 'Add to it' : 'Move to it'}
                </Button>
              }
            >
              {takenWords(taken.name)}
            </Notice>
          )}
          {lines.length === 0 ? (
            <Text as="p" variant="caption" tone="muted">
              No folders
            </Text>
          ) : (
            <div ref={list} className={styles.list}>
              <RovingGroup label="Folders" kind="column" gap={2}>
                {lines.map((line) => {
                  const beside =
                    isLong && line.id === pressed ? underWay : (line.why ?? line.beside);
                  return (
                    <button
                      key={line.id}
                      type="button"
                      className={styles.line}
                      aria-disabled={line.why !== undefined || fixed ? 'true' : undefined}
                      data-marked={line === marked ? '' : undefined}
                      onClick={() => {
                        take(line);
                      }}
                    >
                      <PluginIcon
                        fallback={line.folder?.icon ?? 'plus'}
                        tone={
                          line.folder?.colour === undefined
                            ? 'neutral'
                            : FOLDER_TONES[line.folder.colour]
                        }
                        size={16}
                      />
                      <span className={styles.name} data-ov-clip="">
                        <Text tone={line.why === undefined ? undefined : 'muted'}>{line.name}</Text>
                      </span>
                      {beside === undefined ? null : (
                        <>
                          {' '}
                          <span className={styles.why} data-ov-clip="">
                            <Text variant="caption" tone="muted">
                              {beside}
                            </Text>
                          </span>
                        </>
                      )}
                    </button>
                  );
                })}
              </RovingGroup>
            </div>
          )}
          {kept === undefined ? null : (
            <Text as="p" variant="caption" tone="muted">
              {kept}
            </Text>
          )}
        </Stack>
      </Sheet>
      {question}
    </>
  );
}
