import {
  FileButton,
  FormActions,
  IconButton,
  menuTrigger,
  Select,
  Sheet,
  Text,
  TextInput,
  useMenu,
  type MenuItem,
  type SelectOption,
} from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import { KEYMAP_PROBLEMS } from './project/chords';
import type { KeymapBindings, KeymapProblem } from '../../../shell/chords/bindings';
import { schemeList } from '../../../shell/core/keymap/schemes';
import type { KeymapDocument } from '../../../shell/core/keymap/document';
import { useHeldDraft } from '../../../shell/useHeldDraft';
import styles from './KeymapPage.module.css';
import { Question } from '../../../shell/Question';

const BUILTIN = 'Built in';
const MINE = 'Mine';
const NOT_USER = 'A built-in scheme cannot be changed. Duplicate it first.';

type Dialog = 'rename' | 'delete' | 'import' | undefined;

/** Downloads a scheme's file: the text `exportScheme` wrote, as `<id>.keymap.json`. */
function download(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = `${name}.keymap.json`;
  link.click();
  URL.revokeObjectURL(url);
}

/** The scheme row of the keymap page: the scheme in use, the menu of what can be done to it, and what it is based on. */
export function SchemeBar({
  document: held,
  bindings,
  announce,
}: {
  readonly document: KeymapDocument;
  readonly bindings: KeymapBindings;
  readonly announce: (message: string) => void;
}) {
  const [dialog, setDialog] = useState<Dialog>();
  const [title, setTitle] = useState('');
  const [error, setError] = useState<string>();
  const schemes = useMemo(() => schemeList(held), [held]);
  const active = schemes.find((scheme) => scheme.id === held.active)!;
  const parent = schemes.find((scheme) => scheme.id === active.parent);
  useHeldDraft(
    dialog === 'rename' && title.trim() !== '' && title !== active.title
      ? 'Rename scheme'
      : undefined,
  );
  const options = schemes.map((scheme): SelectOption => ({
    value: scheme.id,
    label: scheme.title,
    group: scheme.builtin ? BUILTIN : MINE,
  }));
  const run = async (
    change: Promise<KeymapProblem | undefined>,
    done?: string,
  ): Promise<boolean> => {
    const problem = await change;
    if (problem !== undefined) {
      setError(KEYMAP_PROBLEMS[problem]);
      announce(KEYMAP_PROBLEMS[problem]);
      return false;
    }

    setError(undefined);
    if (done !== undefined) {
      announce(done);
    }

    return true;
  };

  const items: readonly MenuItem[] = [
    {
      kind: 'action',
      id: 'duplicate',
      label: 'Duplicate',
      icon: 'copy',
      onSelect: () => {
        void run(bindings.duplicateScheme(active.id), 'Scheme duplicated');
      },
    },
    {
      kind: 'action',
      id: 'rename',
      label: 'Rename…',
      icon: 'pencil',
      disabled: active.builtin ? NOT_USER : undefined,
      onSelect: () => {
        setTitle(active.title);
        setError(undefined);
        setDialog('rename');
      },
    },
    {
      kind: 'action',
      id: 'delete',
      label: 'Delete…',
      icon: 'trash',
      destructive: true,
      disabled: active.builtin ? NOT_USER : undefined,
      onSelect: () => {
        setError(undefined);
        setDialog('delete');
      },
    },
    {
      kind: 'action',
      id: 'reset',
      label: parent === undefined ? 'Reset to defaults' : `Reset to ${parent.title}`,
      icon: 'rotate-ccw',
      disabled: active.builtin ? NOT_USER : undefined,
      onSelect: () => {
        void run(bindings.resetAll(), 'Scheme reset');
      },
    },
    { kind: 'separator', id: 'files' },
    {
      kind: 'action',
      id: 'import',
      label: 'Import…',
      icon: 'download',
      onSelect: () => {
        setError(undefined);
        setDialog('import');
      },
    },
    {
      kind: 'action',
      id: 'export',
      label: 'Export…',
      icon: 'arrow-up-from-line',
      onSelect: () => {
        const text = bindings.exportScheme(active.id);
        if (text !== undefined) {
          download(active.id, text);
        }
      },
    },
  ];
  const menu = useMenu(items, held.active);
  const close = (): void => {
    setDialog(undefined);
  };

  const closeIf = (done: boolean): void => {
    if (done) {
      close();
    }
  };

  return (
    <div className={styles.scheme} data-keymap-part="scheme">
      <span className={styles.schemeLabel}>
        <Text>Scheme</Text>
      </span>
      <Select
        label="Scheme"
        width="fill"
        value={active.id}
        options={options}
        onValueChange={(id) => {
          void run(bindings.setScheme(id));
        }}
      />
      <IconButton icon="settings" label="Scheme actions" variant="ghost" {...menuTrigger(menu)} />
      {parent === undefined ? null : (
        <Text variant="caption" tone="muted">
          Based on {parent.title}
        </Text>
      )}
      {error === undefined ? null : (
        <div role="alert" className={styles.error}>
          <Text variant="caption">{error}</Text>
        </div>
      )}
      {dialog === 'rename' ? (
        <Sheet
          title="Rename scheme"
          size="narrow"
          onClose={close}
          footer={
            <FormActions
              cancel={{ label: 'Cancel', onSelect: close }}
              primary={{
                label: 'Rename',
                disabledReason: title.trim() === '' ? 'Name the scheme' : undefined,
                onSelect: () => {
                  void run(bindings.renameScheme(active.id, title.trim())).then(closeIf);
                },
              }}
            />
          }
        >
          <TextInput label="Name" value={title} onValueChange={setTitle} autoFocus />
          {error === undefined ? null : (
            <div role="alert" className={styles.error}>
              <Text variant="caption">{error}</Text>
            </div>
          )}
        </Sheet>
      ) : null}
      {dialog === 'delete' ? (
        <Question
          of="shortcuts"
          title="Delete scheme"
          message={`Schemes based on ${active.title} keep the shortcuts it gave them.`}
          confirmLabel="Delete"
          tone="danger"
          onCancel={close}
          onConfirm={() => {
            void run(bindings.deleteScheme(active.id), 'Scheme deleted').then(closeIf);
          }}
        />
      ) : null}
      {dialog === 'import' ? (
        <Sheet
          title="Import scheme"
          size="narrow"
          onClose={close}
          footer={<FormActions cancel={{ label: 'Close', onSelect: close }} />}
        >
          <FileButton
            accept={['.json', 'application/json']}
            icon="download"
            onFiles={([file]) => {
              if (file !== undefined) {
                void file
                  .text()
                  .then(async (text) => run(bindings.importScheme(text), 'Scheme imported'))
                  .then(closeIf);
              }
            }}
          >
            Choose file…
          </FileButton>
          {error === undefined ? null : (
            <div role="alert" className={styles.error}>
              <Text variant="caption">{error}</Text>
            </div>
          )}
        </Sheet>
      ) : null}
    </div>
  );
}
