import { Field, FormActions, Notice, SectionCard, SecretInput, Select, Sheet, TextInput, type SelectOption } from '@omniviewdev/kit';
import { useEffect, useState } from 'react';
import { hasProblems, materialOf, problemsOf, withoutSecrets, type Declared } from './core/entry';
import type { Row } from './core/types';
import { ENTRY } from './core/words';
import type { CredentialsStore } from './store';

// The form that enters a stored credential, replaces what one holds, or renames it: kit `Sheet`, one `Field` for each field the plugin declares for the type (`GetCredentialDeclarations`), a secret in the kit's `SecretInput` (it draws no value and
// echoes nothing) and the rest in a `TextInput`, grouped in the kit's sections. What a person types lives in this component's state while the form is open and is sent in the one call that keeps it: it goes to no query, no mutation hook, no
// draft, no log, and the form is no buffer of a secret: once the host refuses, the name and what is not secret stay and the secrets are dropped (the person types them again), and another type starts with nothing typed. What was typed is kept
// by the field's name in a `Map` (a name is the plugin's text, and `constructor` and `__proto__` are names objects have). Replacing replaces everything a credential holds (the host checks the new material against the type as a new
// credential's), so every required field is entered again. A type with a field that takes several lines is listed and cannot be entered here yet.

export type EntryMode =
  | { readonly kind: 'create' }
  | { readonly kind: 'replace'; readonly row: Row }
  | { readonly kind: 'rename'; readonly row: Row };

type EntrySheetProps = {
  readonly mode: EntryMode;
  /** The plugins a new credential may be kept for. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  readonly store: Pick<CredentialsStore, 'create' | 'declared' | 'rename' | 'replace'>;
  readonly onClose: () => void;
};

/** The form is made again for another plugin (keyed), so that nothing typed for one plugin is sent to another. */
export function EntrySheet(props: EntrySheetProps) {
  const [plugin, setPlugin] = useState(props.mode.kind === 'create' ? (props.offering[0]?.id ?? '') : props.mode.row.plugin);
  return <EntryForm key={plugin} {...props} plugin={plugin} onPlugin={setPlugin} />;
}

type EntryFormProps = EntrySheetProps & { readonly plugin: string; readonly onPlugin: (plugin: string) => void };

/** The longest label, in bytes, until the host has said. */
const LABEL_BYTES = 256;

/** What a person has typed, when nothing yet. */
const NOTHING_TYPED: ReadonlyMap<string, string> = new Map();

function EntryForm({ mode, offering, store, onClose, plugin, onPlugin }: EntryFormProps) {
  const row = mode.kind === 'create' ? undefined : mode.row;
  // `null` while the host is read, `undefined` when it could not say.
  const [declared, setDeclared] = useState<Declared | undefined | null>(null);
  const [typeId, setTypeId] = useState(row?.type ?? '');
  const [label, setLabel] = useState(mode.kind === 'rename' ? mode.row.label : '');
  const [values, setValues] = useState(NOTHING_TYPED);
  const [tried, setTried] = useState(false);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);

  useEffect(() => {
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
  const problems = problemsOf(withFields ? type : undefined, { label, values }, ready?.maxLabel ?? LABEL_BYTES, labelled);
  const options: SelectOption[] = (ready?.types ?? []).map((candidate) => ({ value: candidate.id, label: candidate.enterable ? candidate.word : `${candidate.word} (${ENTRY.unfinished})`, disabled: !candidate.enterable }));
  const blocked =
    declared === null ? ENTRY.reading
      : ready === undefined ? ENTRY.unread
        : withFields && type === undefined ? (mode.kind === 'create' ? ENTRY.noType : ENTRY.replace.untyped)
          : withFields && type?.enterable === false ? `${type.word}: ${ENTRY.unfinished}`
            : undefined;

  const setValue = (name: string, text: string): void => {
    setValues((current) => new Map(current).set(name, text));
  };

  // Another type is another set of fields: what was typed for the one is not carried to the other, so that a secret typed for a type is not sent for a type that has a field of the same name.
  const chooseType = (next: string): void => {
    setTypeId(next);
    setValues(NOTHING_TYPED);
  };

  const submit = (): void => {
    setTried(true);
    if (pending || blocked !== undefined || hasProblems(problems)) {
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
        setFailure(why);
      }
    });
  };

  return (
    <Sheet
      title={ENTRY[mode.kind].title}
      icon="key-round"
      size="narrow"
      meta={row?.label}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="entry"
      footer={<FormActions cancel={{ label: 'Cancel', onSelect: onClose }} primary={{ label: ENTRY[mode.kind].confirm, onSelect: submit, busy: pending, disabledReason: blocked }} />}
    >
      {mode.kind === 'replace' ? <Notice tone="info">{ENTRY.replace.note}</Notice> : null}
      {declared === null ? <Notice tone="info">{ENTRY.reading}</Notice> : null}
      {declared === undefined ? <Notice tone="error">{ENTRY.unread}</Notice> : null}
      {ready?.types.length === 0 ? <Notice tone="info">{ENTRY.nothing}</Notice> : null}
      {ready === undefined || ready.types.length === 0 ? null : (
        <>
          {labelled ? (
            <SectionCard title="Credential" level={3} pad>
              {mode.kind === 'create' && offering.length > 1 ? (
                <Field label="Plugin">
                  <Select value={plugin} onValueChange={onPlugin} options={offering.map((offered) => ({ value: offered.id, label: offered.name }))} />
                </Field>
              ) : null}
              {mode.kind === 'create' ? (
                <Field label="Type" required>
                  <Select value={typeId} onValueChange={chooseType} options={options} placeholder="Choose a type" />
                </Field>
              ) : null}
              <Field label="Name" required lane message={tried && problems.label !== undefined ? { kind: 'error', text: problems.label } : undefined}>
                <TextInput value={label} onValueChange={setLabel} />
              </Field>
            </SectionCard>
          ) : null}
          {withFields && type?.enterable === true ? (
            <SectionCard title="Values" level={3} pad>
              {type.fields.map((field) => {
                const problem = tried ? problems.fields.get(field.name) : undefined;
                return (
                  <Field key={field.name} label={field.name} required={field.required} aside={field.secret ? 'secret' : undefined} lane message={problem === undefined ? undefined : { kind: 'error', text: problem }}>
                    {field.secret ? (
                      <SecretInput
                        presence="unset"
                        changed={(values.get(field.name) ?? '') !== ''}
                        onValueChange={(text) => {
                          setValue(field.name, text);
                        }}
                      />
                    ) : (
                      <TextInput
                        value={values.get(field.name) ?? ''}
                        onValueChange={(text) => {
                          setValue(field.name, text);
                        }}
                      />
                    )}
                  </Field>
                );
              })}
            </SectionCard>
          ) : null}
        </>
      )}
      {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
    </Sheet>
  );
}
