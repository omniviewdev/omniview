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
import { useRef, useState, type KeyboardEvent } from 'react';
import { clip } from '../../../shell';
import { FOLDER_TONES } from '../home/homeRows';
import type { HomeConnectionRow, HomeFolder } from '../home/Home';
import { alsoKept, folded, folderNamed, takenWords } from './folderNames';
import type { FolderNamed, Folders } from '../../../shell/organization/contracts';
import { whyNot } from './folders';
import styles from './FolderPanel.module.css';
import { useSaving } from './useSaving';

// The panel that puts a connection into a folder: a field that finds one or names a new one, and the folders under it. Those that an app keeps are there too, so that nobody makes a second one without seeing the first.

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

export type FolderPanelProps = {
  readonly connection: HomeConnectionRow;
  readonly folders: readonly HomeFolder[];
  readonly actions: Pick<Folders, 'add' | 'create' | 'unsaved'>;
  readonly onClose: () => void;
};

export function FolderPanel({ connection, folders, actions, onClose }: FolderPanelProps) {
  const [query, setQuery] = useState('');
  const { busy, answer, forget, save, close, question } = useSaving({
    name: connection.name,
    // What is typed here looks for a folder: nothing is lost with it.
    isDirty: false,
    actions,
    onClose,
  });
  const list = useRef<HTMLDivElement>(null);

  const name = query.trim();
  const lines: Line[] = folders
    .filter((folder) => folded(folder.name).includes(folded(name)))
    .map((folder) => {
      const above = folders.find(({ key }) => key === folder.parent);
      return {
        id: folder.key,
        name: folder.name,
        folder,
        why:
          folder.keeper !== undefined
            ? `Kept in ${folder.keeper.name}`
            : folder.rows.some(({ id }) => id === connection.id)
              ? `Already in ${folder.name}`
              : undefined,
        beside: above && `In ${above.name}`,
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
    void save(async () =>
      folder === undefined ? actions.create(name, [connection]) : actions.add(folder, [connection]),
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

  const taken: FolderNamed | undefined =
    answer?.kind === 'taken'
      ? { key: answer.folder, name: folders.find(({ key }) => key === answer.folder)?.name ?? name }
      : undefined;
  const kept = name !== '' && exact === undefined ? alsoKept(folders, name) : undefined;
  return (
    <>
      <Sheet
        title="Add to folder"
        icon="folder"
        size="narrow"
        meta={connection.name}
        identity={connection.identity}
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
                  onClick={() => {
                    void save(async () => actions.add(taken, [connection]));
                  }}
                >
                  Add to it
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
                {lines.map((line) => (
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
                    {line.why === undefined && line.beside === undefined ? null : (
                      <>
                        {' '}
                        <span className={styles.why} data-ov-clip="">
                          <Text variant="caption" tone="muted">
                            {line.why ?? line.beside}
                          </Text>
                        </span>
                      </>
                    )}
                  </button>
                ))}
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
