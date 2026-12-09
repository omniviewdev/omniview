import { Field, FormActions, Notice, RichSelect, SectionCard, SecretInput, Sheet, TextArea, TextInput, type RichSelectOption } from '@omniviewdev/kit';
import { useEffect, useState, type ReactNode } from 'react';
import { inLabels, materialOf, problemsOf, reasonOf, withoutSecrets, withPlain, type Declared, type EntryField } from './core/entry';
import type { Row } from './core/types';
import { ENTRY, FORM } from './core/words';
import { tileVisual, typeTileOf } from './look';
import { NO_MARK, useMarks, visualOf } from './marks';
import type { CredentialsStore } from './store';

// The form that enters a stored credential, replaces what one holds, or renames it: kit `Sheet`, one `Field` for each field the plugin declares for the type (`GetCredentialDeclarations`), grouped in the kit's sections. A field is drawn as it is declared: a secret
// in the kit's `SecretInput` (it draws no value and echoes nothing), the rest in a `TextInput`, and a field that takes several lines (a key, a certificate) in a `TextArea`, or, a secret, in `SecretInput` of several lines (it covers the text with bullets and
// keeps it out of the page until Show), each held to the byte limit the type declares and keeping a paste as the field holds it (line endings are LF, as a textarea holds them). What a person types lives in this component's state while the form is open and is sent in the one call that keeps it: it goes to
// no query, no mutation hook, no draft, no log, and the form is no buffer of a secret: once the host refuses, the name and what is not secret stay and the secrets are dropped (the person types them again), another type starts with nothing typed, and
// Escape in a secret that holds text empties the box and the form with it. What was typed is kept by the field's name in a `Map` (a name is the plugin's text, and `constructor` and `__proto__` are names objects have). Replacing replaces everything a
// credential holds (the host checks the new material against the type as a new credential's), so every secret is entered again, and the fields that are no secret start from what the credential holds (`GetCredentialPlainFields`: the host reads them from its record).

export type EntryMode =
  | { readonly kind: 'create' }
  | { readonly kind: 'replace'; readonly row: Row }
  | { readonly kind: 'rename'; readonly row: Row };

type EntrySheetProps = {
  readonly mode: EntryMode;
  /** The plugins a new credential may be kept for. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  readonly store: Pick<CredentialsStore, 'create' | 'declared' | 'plain' | 'rename' | 'replace'>;
  readonly onClose: () => void;
};

/** The form is made again for another plugin (keyed), so that nothing typed for one plugin is sent to another. A new credential is kept for the plugin the person chooses: none is chosen for them, unless only one is offered. */
export function EntrySheet(props: EntrySheetProps) {
  const [plugin, setPlugin] = useState(props.mode.kind === 'create' ? (props.offering.length === 1 ? (props.offering[0]?.id ?? '') : '') : props.mode.row.plugin);
  return <EntryForm key={plugin} {...props} plugin={plugin} onPlugin={setPlugin} />;
}

type EntryFormProps = EntrySheetProps & { readonly plugin: string; readonly onPlugin: (plugin: string) => void };

/** The longest label, in bytes, until the host has said. */
const LABEL_BYTES = 256;

/** The lines a field of several lines shows before it scrolls; the person can pull its lower edge to see more. */
const LINES = 6;

/** What a person has typed, when nothing yet. */
const NOTHING_TYPED: ReadonlyMap<string, string> = new Map();

function EntryForm({ mode, offering, store, onClose, plugin, onPlugin }: EntryFormProps) {
  const row = mode.kind === 'create' ? undefined : mode.row;
  // `null` while the host is read, `undefined` when it could not say.
  const [declared, setDeclared] = useState<Declared | undefined | null>(null);
  const [typeId, setTypeId] = useState(row?.type ?? '');
  const [label, setLabel] = useState(mode.kind === 'rename' ? mode.row.label : '');
  const [values, setValues] = useState(NOTHING_TYPED);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);

  useEffect(() => {
    // Nothing is read for a plugin that is not chosen yet.
    if (plugin === '') {
      return undefined;
    }

    let live = true;
    void store.declared(plugin).then((read) => {
      if (live) {
        setDeclared(read);
      }
    });
    return () => {
      live = false;
    };
  }, [plugin, store]);

  const labelled = mode.kind !== 'replace';
  const withFields = mode.kind !== 'rename';
  const ready = declared ?? undefined;
  const type = ready?.types.find((candidate) => candidate.id === typeId);

  // A replacement starts from what the credential holds of the fields that are no secret: asked once the type is known, for the one credential. A read that fails leaves the form as it was, and what a person typed meanwhile stays.
  const replacing = mode.kind === 'replace' ? mode.row.id : undefined;
  const replacedType = replacing === undefined ? undefined : type;
  useEffect(() => {
    if (replacing === undefined || replacedType === undefined) {
      return undefined;
    }

    let live = true;
    void store.plain(plugin, replacing).then((plain) => {
      if (live && plain !== undefined) {
        setValues((current) => withPlain(current, replacedType, plain));
      }
    });
    return () => {
      live = false;
    };
  }, [plugin, replacing, replacedType, store]);

  const problems = problemsOf(withFields ? type : undefined, { label, values }, ready?.maxLabel ?? LABEL_BYTES, labelled);
  const typeOptions: RichSelectOption[] = (ready?.types ?? []).map((candidate) => ({ value: candidate.id, label: candidate.word, visual: tileVisual(typeTileOf(candidate.id)) }));
  const marks = useMarks();
  const pluginOptions: RichSelectOption[] = offering.map((offered) => ({ value: offered.id, label: offered.name, visual: visualOf(marks.get(offered.id) ?? NO_MARK) }));
  // The first thing to do, in the order the form is drawn: choose the plugin, wait for what it declares, choose the type, then the name and each required field.
  const blocked =
    mode.kind === 'create' && plugin === '' ? ENTRY.reason.plugin
      : declared === null ? ENTRY.reading
        : ready === undefined ? ENTRY.unread
          : withFields && type === undefined ? (mode.kind === 'create' ? ENTRY.noType : ENTRY.replace.untyped)
            : reasonOf(withFields ? type : undefined, { label, values }, ready.maxLabel, labelled);
  // A line of a key does not fit the narrow sheet: a type with a field of several lines is drawn in the standard one.
  const several = withFields && type?.fields.some((field) => field.multiline) === true;
  // The plugin is asked for before anything is read; nothing is read, and nothing says so, for a plugin that is not chosen yet.
  const choosing = mode.kind === 'create' && offering.length > 1;
  const reading = plugin !== '' && declared === null;
  const usable = ready !== undefined && ready.types.length > 0;

  const setValue = (name: string, text: string): void => {
    setValues((current) => new Map(current).set(name, text));
  };

  // Another type is another set of fields: what was typed for the one is not carried to the other, so that a secret typed for a type is not sent for a type that has a field of the same name.
  const chooseType = (next: string): void => {
    setTypeId(next);
    setValues(NOTHING_TYPED);
  };

  const submit = (): void => {
    if (pending || blocked !== undefined) {
      return;
    }

    setPending(true);
    setFailure(undefined);
    const draft = { label, values };
    const sent =
      mode.kind === 'create' && type !== undefined ? store.create(plugin, type.id, label.trim(), materialOf(type, draft))
        : mode.kind === 'replace' && type !== undefined ? store.replace(plugin, mode.row.id, materialOf(type, draft))
          : mode.kind === 'rename' ? store.rename(plugin, mode.row.id, label.trim())
            : undefined;
    void sent?.then((why) => {
      setPending(false);
      if (why === undefined) {
        onClose();
      } else {
        // A refusal is no reason to keep a secret in the page: the form keeps the name and what is not secret, and the person types the secrets again.
        setValues((current) => withoutSecrets(current, type));
        setFailure(type === undefined ? why : inLabels(why, type.fields));
      }
    });
  };

  // What is missing is the reason the command is off; what is there and wrong (too long) is said at its field. A field is its label (its name read as words), a lock where it holds a secret, and the control the declaration asks for.
  const fieldOf = (field: EntryField): ReactNode => {
    const text = values.get(field.name) ?? '';
    const problem = text === '' ? undefined : problems.fields.get(field.name);
    const limit = field.maxBytes > 0 ? field.maxBytes : undefined;
    const change = (next: string): void => {
      setValue(field.name, next);
    };

    // Escape (or Clear) in a secret empties its box: the form forgets what it held, or the box would look empty and the host would be sent the text.
    const forget = (): void => {
      setValue(field.name, '');
    };

    return (
      <Field key={field.name} label={field.label} required={field.required} mark={field.secret ? FORM.secret : undefined} layout="stacked" lane message={problem === undefined ? undefined : { kind: 'error', text: problem }}>
        {field.secret ? (
          field.multiline ? (
            <SecretInput multiline presence="unset" changed={text !== ''} rows={LINES} maxBytes={limit} onValueChange={change} onRevert={forget} />
          ) : (
            <SecretInput presence="unset" changed={text !== ''} onValueChange={change} onRevert={forget} />
          )
        ) : field.multiline ? (
          <TextArea mono value={text} rows={LINES} maxBytes={limit} onValueChange={change} />
        ) : (
          <TextInput value={text} onValueChange={change} />
        )}
      </Field>
    );
  };

  // The fields of the type in the groups a person reads them in: what must be entered, then what may be left empty. A type with nothing that may be left empty has the one group, and so has a type with nothing that must be entered.
  const entered = withFields ? (type?.fields.filter((field) => field.required) ?? []) : [];
  const optional = withFields ? (type?.fields.filter((field) => !field.required) ?? []) : [];
  const groups = [
    { title: 'Values', fields: entered },
    { title: entered.length === 0 ? 'Values' : FORM.optional, fields: optional },
  ].filter((group) => group.fields.length > 0);

  return (
    <Sheet
      title={ENTRY[mode.kind].title}
      icon="key-round"
      size={several ? 'standard' : 'narrow'}
      meta={row?.label}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="entry"
      footer={<FormActions cancel={{ label: 'Cancel', onSelect: onClose }} primary={{ label: ENTRY[mode.kind].confirm, onSelect: submit, busy: pending, disabledReason: blocked }} />}
    >
      {mode.kind === 'replace' ? <Notice tone="info">{ENTRY.replace.note}</Notice> : null}
      {reading ? <Notice tone="info">{ENTRY.reading}</Notice> : null}
      {declared === undefined ? <Notice tone="error">{ENTRY.unread}</Notice> : null}
      {ready?.types.length === 0 ? <Notice tone="info">{ENTRY.nothing}</Notice> : null}
      {labelled && (choosing || usable) ? (
        <SectionCard title="Credential" level={3} pad>
          {choosing ? (
            <Field label="Plugin" required layout="stacked" lane>
              <RichSelect value={plugin} onValueChange={onPlugin} options={pluginOptions} placeholder="Choose a plugin" />
            </Field>
          ) : null}
          {usable && mode.kind === 'create' ? (
            <Field label="Type" required layout="stacked" lane>
              <RichSelect value={typeId} onValueChange={chooseType} options={typeOptions} placeholder="Choose a type" />
            </Field>
          ) : null}
          {usable ? (
            <Field label="Name" required layout="stacked" lane message={label.trim() !== '' && problems.label !== undefined ? { kind: 'error', text: problems.label } : undefined}>
              <TextInput value={label} onValueChange={setLabel} />
            </Field>
          ) : null}
        </SectionCard>
      ) : null}
      {groups.map((group) => (
        <SectionCard key={group.title} title={group.title} level={3} pad>
          {group.fields.map(fieldOf)}
        </SectionCard>
      ))}
      {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
    </Sheet>
  );
}
