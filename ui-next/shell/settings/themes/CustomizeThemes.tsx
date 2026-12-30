import { Button, Field, Select, Sheet, Text, TextInput, ThemeGallery } from '@omniviewdev/kit';
import {
  isThemeColor,
  type CompileThemeFamily,
  type EffectiveThemeDefinition,
} from '@omniviewdev/kit/theme';
import { useCallback, useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import * as ThemeService from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/themeservice';
import { useThemePreview, type ThemePreview } from '../../../appearance';
import { exportUserTheme, ThemeExportError } from '../../../themeExport';
import { isNativeWindow } from '../../core/native';
import { useHeldDraft } from '../../useHeldDraft';
import { ThemePaletteEditor } from './ThemePaletteEditor';
import { ThemeRoles } from './ThemeRoles';
import {
  compileDraft,
  newFamily,
  type DraftEdits,
  type HexColor,
  type UserTheme,
} from './themeDraft';
import styles from './CustomizeThemes.module.css';

type Catalog = ThemePreview['catalog'];
type Draft = {
  readonly family: CompileThemeFamily;
  readonly original: CompileThemeFamily;
  readonly variantID: string;
  readonly saved?: UserTheme;
  readonly invalid: ReadonlyMap<string, string>;
};
type Decision =
  | { readonly kind: 'rename' | 'delete' | 'close' }
  | { readonly kind: 'switch'; readonly id: string };
type Operation = 'save' | 'rename' | 'delete' | 'export';

function asTheme(record: {
  readonly id: string;
  readonly revision: string;
  readonly family: unknown;
}): UserTheme {
  return { ...record, family: record.family as CompileThemeFamily };
}

function startDraft(
  base: EffectiveThemeDefinition,
  records: readonly UserTheme[],
  selected?: string,
): Draft {
  const familyID = 'family' in base && base.owner.kind === 'user' ? base.family?.id : undefined;
  const source = familyID ? records.find((record) => record.id === familyID) : undefined;
  const saved = selected === undefined ? source : records.find((record) => record.id === selected);
  if (saved) {
    const active = saved === source ? base.id.slice(base.id.lastIndexOf('/') + 1) : undefined;
    const variantID =
      saved.family.variants.find((variant) => variant.id === active)?.id ??
      saved.family.variants[0].id;
    return { family: saved.family, original: saved.family, variantID, saved, invalid: new Map() };
  }

  const { family, variantID } = newFamily(base, `theme-${crypto.randomUUID()}`, source);
  return { family, original: family, variantID, invalid: new Map() };
}

function errorMessage(error: unknown, action: 'open' | Operation) {
  if (error instanceof ThemeExportError) {
    return error.message;
  }

  const message = error instanceof Error ? error.message : typeof error === 'string' ? error : '';
  const details =
    /user_theme_(?:conflict|not_found|invalid|forbidden|unavailable|storage|limit):\s*(.+)/u.exec(
      message,
    )?.[1];
  return details ?? `Couldn’t ${action} ${action === 'open' ? 'personal themes' : 'this theme'}.`;
}

function DecisionSheet({
  decision,
  name,
  busy,
  error,
  onCancel,
  onConfirm,
}: {
  readonly decision: Decision;
  readonly name: string;
  readonly busy: string | undefined;
  readonly error: string | undefined;
  readonly onCancel: () => void;
  readonly onConfirm: (value: string) => void;
}) {
  const [value, setValue] = useState(name);
  const renaming = decision.kind === 'rename';
  const deleting = decision.kind === 'delete';
  const label = renaming ? 'Rename theme' : deleting ? 'Delete theme' : 'Discard changes';
  const locked = busy ?? (renaming && value.trim() === '' ? 'Enter a theme name.' : undefined);
  const confirm = () => {
    if (locked === undefined) {
      onConfirm(value.trim());
    }
  };

  return (
    <Sheet
      title={label}
      size="narrow"
      onClose={onCancel}
      closeDisabledReason={busy}
      footer={
        <div className={styles.commands}>
          <Button onClick={onCancel} disabledReason={busy}>
            Cancel
          </Button>
          <Button
            variant="primary"
            tone={renaming ? 'neutral' : 'danger'}
            disabledReason={locked}
            onClick={confirm}
          >
            {label}
          </Button>
        </div>
      }
    >
      {renaming ? (
        <Field
          label="Theme name"
          layout="stacked"
          help="Changing the name keeps your theme choices and color edits."
        >
          <TextInput
            value={value}
            onValueChange={setValue}
            onCommit={confirm}
            maxLength={80}
            disabledReason={busy}
            autoFocus
          />
        </Field>
      ) : (
        <Text as="p">
          {deleting
            ? `Delete “${name}” and its variants? This can’t be undone.`
            : 'Leave this draft without saving its changes?'}
        </Text>
      )}
      {error ? (
        <p className={styles.error} role="alert">
          {error}
        </p>
      ) : null}
    </Sheet>
  );
}

function ThemeEditor({
  base,
  catalog,
  onClose,
}: {
  readonly base: EffectiveThemeDefinition;
  readonly catalog: Catalog;
  readonly onClose: () => void;
}) {
  const [records, setRecords] = useState<readonly UserTheme[]>();
  const [draft, setDraft] = useState<Draft>();
  const [reload, setReload] = useState(0);
  const [busy, setBusy] = useState<Operation>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [decision, setDecision] = useState<Decision>();
  const [native] = useState(isNativeWindow);
  const themes = useSyncExternalStore(catalog.subscribe, catalog.getSnapshot, catalog.getSnapshot);
  const resolveParent = useCallback(
    (id: string) =>
      themes.some((theme) => theme.id === id) ? catalog.getDefinition(id) : undefined,
    [catalog, themes],
  );

  useEffect(() => {
    let active = true;
    void ThemeService.ListUserThemes().then(
      (listed) => {
        if (!active) {
          return;
        }

        const next = (listed ?? []).map(asTheme);
        setRecords(next);
        // Read again when its hidden page is shown: what is being edited stays.
        setDraft((current) => current ?? startDraft(base, next));
      },
      (failure: unknown) => {
        if (active) {
          setError(errorMessage(failure, 'open'));
        }
      },
    );
    return () => {
      active = false;
    };
  }, [base, reload]);

  const family = draft?.family;
  const variant = family?.variants.find((item) => item.id === draft?.variantID);
  const result = useMemo(
    () => (family && variant ? compileDraft(family, variant.id, resolveParent) : undefined),
    [family, variant, resolveParent],
  );
  const definition = result?.ok ? result.definition : result?.draft;
  const dirty = draft !== undefined && (draft.family !== draft.original || draft.invalid.size > 0);
  // A value that was typed and typed back is no change to ask about, though the draft is another object.
  useHeldDraft(
    dirty &&
      (draft.invalid.size > 0 || JSON.stringify(draft.family) !== JSON.stringify(draft.original))
      ? `Theme ${draft.family.name}`
      : undefined,
  );
  const busyReason = busy ? 'Wait for the theme operation to finish.' : undefined;
  const saveReason =
    busyReason ??
    (!family
      ? 'Personal themes are not ready.'
      : family.name.trim() === ''
        ? 'Enter a theme name.'
        : draft?.invalid.size
          ? 'Correct or revert the invalid color fields.'
          : result && !result.ok
            ? 'Resolve this variant’s contrast or theme errors before saving.'
            : draft?.saved && !dirty
              ? 'No changes to save.'
              : undefined);
  const exportReason =
    busyReason ??
    (!native
      ? 'Export needs the desktop app.'
      : !draft?.saved
        ? 'Save this theme before exporting.'
        : undefined);

  const edits: DraftEdits = {
    disabledReason: busyReason,
    invalid: draft?.invalid ?? new Map(),
    change: (edit) => {
      setDraft((current) => current && { ...current, family: edit(current.family) });
    },
    color: (key, text, apply) => {
      setDraft((current) => {
        if (!current) {
          return current;
        }

        if (!isThemeColor(text)) {
          return { ...current, invalid: new Map(current.invalid).set(key, text) };
        }

        const invalid = current.invalid.has(key) ? new Map(current.invalid) : undefined;
        invalid?.delete(key);
        const next = apply ? apply(current.family, text as HexColor) : current.family;
        return { ...current, family: next, invalid: invalid ?? current.invalid };
      });
    },
  };

  const operate = async (action: Operation, run: () => Promise<void>) => {
    setBusy(action);
    setError('');
    setNotice('');
    try {
      await run();
    } catch (failure) {
      setError(errorMessage(failure, action));
    } finally {
      setBusy(undefined);
    }
  };

  const remember = (saved: UserTheme) => {
    setRecords((current) => [...(current ?? []).filter((record) => record.id !== saved.id), saved]);
  };

  const save = () => {
    if (!draft || !family || saveReason) {
      return;
    }

    for (const item of family.variants) {
      const check = item.id === variant?.id ? result : compileDraft(family, item.id, resolveParent);
      if (check && !check.ok) {
        setDraft({ ...draft, variantID: item.id });
        setError(`Can’t save “${item.name}”: ${check.errors[0]?.message}`);
        return;
      }
    }

    void operate('save', async () => {
      const document =
        family.name.trim() === family.name ? family : { ...family, name: family.name.trim() };
      const saved = asTheme(
        await ThemeService.SaveUserTheme(JSON.stringify(document), draft.saved?.revision ?? ''),
      );
      remember(saved);
      setDraft({ ...draft, family: saved.family, original: saved.family, saved });
      setNotice('Theme saved. Find it under Yours in Appearance.');
    });
  };

  const openDraft = (id: string) => {
    if (!records) {
      return;
    }

    setDraft(startDraft(base, records, id));
    setError('');
    setNotice('');
  };

  const ask = (action: Decision) => {
    setError('');
    setDecision(action);
  };

  const close = () => {
    if (dirty) {
      ask({ kind: 'close' });
    } else {
      onClose();
    }
  };

  const confirm = (name: string) => {
    if (!decision) {
      return;
    }

    if (decision.kind === 'close') {
      onClose();
    } else if (decision.kind === 'switch') {
      openDraft(decision.id);
      setDecision(undefined);
    } else if (draft?.saved) {
      const { id, revision } = draft.saved;
      const action = decision.kind;
      void operate(action, async () => {
        if (action === 'rename') {
          const saved = asTheme(await ThemeService.RenameUserTheme(id, name, revision));
          remember(saved);
          setDraft({
            ...draft,
            family: dirty ? { ...draft.family, name: saved.family.name } : saved.family,
            original: saved.family,
            saved,
          });
          setNotice('Theme renamed.');
        } else {
          await ThemeService.DeleteUserTheme(id, revision);
          const remaining = (records ?? []).filter((record) => record.id !== id);
          setRecords(remaining);
          setDraft(startDraft(base, remaining, ''));
          setNotice('Theme deleted.');
        }

        setDecision(undefined);
      });
    }
  };

  const exportTheme = () => {
    if (!draft?.saved || exportReason) {
      return;
    }

    const { family: saved, revision } = draft.saved;
    void operate('export', async () => {
      const folder = await exportUserTheme(saved, revision, (id) => catalog.getDefinition(id));
      if (folder) {
        setNotice(`Theme exported to ${folder}.`);
      }
    });
  };

  const footer = (
    <div className={styles.footer}>
      <div className={styles.messages}>
        {error && !decision ? (
          <p
            className={styles.error}
            role="alert"
            tabIndex={error.includes('\n') ? 0 : undefined}
            data-ov-scroll-region={error.includes('\n') ? '' : undefined}
          >
            {error}
          </p>
        ) : null}
        <p className={styles.note} role="status">
          {notice || (draft ? saveReason : undefined)}
        </p>
      </div>
      <div className={styles.commands}>
        {draft?.saved ? (
          <>
            <Button
              size="compact"
              disabledReason={busyReason}
              onClick={(event) => {
                event.currentTarget.focus();
                ask({ kind: 'rename' });
              }}
            >
              Rename
            </Button>
            <Button
              size="compact"
              tone="danger"
              disabledReason={busyReason}
              onClick={(event) => {
                event.currentTarget.focus();
                ask({ kind: 'delete' });
              }}
            >
              Delete
            </Button>
            <Button
              size="compact"
              disabledReason={exportReason}
              busy={busy === 'export'}
              description="Exports the saved version."
              onClick={exportTheme}
            >
              Export theme
            </Button>
          </>
        ) : null}
        <Button size="compact" onClick={close} disabledReason={busyReason}>
          Done
        </Button>
        <Button
          size="compact"
          variant="primary"
          disabledReason={saveReason}
          busy={busy === 'save'}
          onClick={save}
        >
          Save theme
        </Button>
      </div>
    </div>
  );

  const content =
    draft && family && records && result && variant ? (
      <div className={styles.layout}>
        <aside className={styles.inspector} data-ov-scrolls="pane" aria-label="Theme editor">
          <div className={styles.identity}>
            <Field label="Personal theme" layout="stacked" disabledReason={busyReason}>
              <Select
                value={draft.saved?.id ?? ''}
                onValueChange={(id) => {
                  if (dirty) {
                    ask({ kind: 'switch', id });
                  } else {
                    openDraft(id);
                  }
                }}
                options={[
                  { value: '', label: `New from ${base.name}` },
                  ...[...records]
                    .sort((a, b) => a.family.name.localeCompare(b.family.name))
                    .map((record) => ({ value: record.id, label: record.family.name })),
                ]}
              />
            </Field>
            <Field label="Theme name" layout="stacked">
              <TextInput
                value={family.name}
                onValueChange={(name) => {
                  edits.change((current) => ({ ...current, name }));
                }}
                readOnly={draft.saved !== undefined}
                disabledReason={busyReason}
                maxLength={80}
              />
            </Field>
            {family.variants.length > 1 ? (
              <Field label="Variant" layout="stacked" disabledReason={busyReason}>
                <Select
                  value={variant.id}
                  onValueChange={(variantID) => {
                    setDraft({ ...draft, variantID });
                  }}
                  options={family.variants.map((item) => ({ value: item.id, label: item.name }))}
                />
              </Field>
            ) : null}
            {definition?.missingParent ? (
              <p className={styles.note} role="status">
                Base theme unavailable. Using {definition.base} until it returns.
              </p>
            ) : null}
            {draft.saved && !native ? (
              <p className={styles.note}>Export needs the desktop app.</p>
            ) : null}
            {draft.saved && dirty && native ? (
              <p className={styles.note}>Export uses the saved version.</p>
            ) : null}
          </div>
          <ThemePaletteEditor
            key={family.id}
            family={family}
            sample={definition?.colors.accent ?? base.colors.accent}
            edits={edits}
          />
          {definition ? (
            <ThemeRoles
              key={`${family.id}/${variant.id}`}
              family={family}
              variant={variant}
              result={result}
              definition={definition}
              resolveParent={resolveParent}
              edits={edits}
            />
          ) : (
            <p className={styles.error} role="alert">
              {!result.ok ? result.errors[0]?.message : 'No preview available.'}
            </p>
          )}
        </aside>
        <section className={styles.preview} data-ov-scrolls="pane" aria-label="Live preview">
          <Text as="h3" variant="title">
            Live preview
          </Text>
          {definition ? (
            <ThemeGallery definition={definition} />
          ) : (
            <p className={styles.note}>Resolve this variant’s theme errors to preview it.</p>
          )}
        </section>
      </div>
    ) : (
      <div className={styles.waiting}>
        {error ? (
          <Button
            onClick={() => {
              setError('');
              setReload((attempt) => attempt + 1);
            }}
          >
            Retry
          </Button>
        ) : (
          <Text as="p">Loading personal themes…</Text>
        )}
      </div>
    );

  return (
    <>
      <Sheet
        title="Customize theme"
        meta="Personal themes only. Installed themes stay unchanged."
        size="settings"
        icon="paintbrush"
        onClose={close}
        closeDisabledReason={busyReason}
        footer={footer}
        data-ov-form={draft ? 'theme' : undefined}
      >
        {content}
      </Sheet>
      {decision && draft ? (
        <DecisionSheet
          decision={decision}
          name={draft.saved?.family.name ?? draft.family.name}
          busy={busyReason}
          error={error}
          onCancel={() => {
            setDecision(undefined);
            setError('');
          }}
          onConfirm={confirm}
        />
      ) : null}
    </>
  );
}

export function CustomizeThemes() {
  const preview = useThemePreview();
  const [base, setBase] = useState<EffectiveThemeDefinition>();
  if (!preview) {
    return null;
  }

  return (
    <>
      <Button
        size="row"
        variant="ghost"
        icon="paintbrush"
        onClick={(event) => {
          event.currentTarget.focus();
          setBase(preview.catalog.getDefinition(preview.committed()));
        }}
      >
        Customize
      </Button>
      {base ? (
        <div
          className={styles.modalBoundary}
          role="presentation"
          onKeyDown={(event) => {
            // Native Settings closes on a bubbled Escape. Keep the default dialog cancel, not the window close.
            if (event.key === 'Escape') {
              event.stopPropagation();
            }
          }}
        >
          <ThemeEditor
            base={base}
            catalog={preview.catalog}
            onClose={() => {
              setBase(undefined);
            }}
          />
        </div>
      ) : null}
    </>
  );
}
