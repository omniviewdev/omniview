import {
  Button,
  Field,
  FormActions,
  Notice,
  SectionCard,
  SecretInput,
  Select,
  Sheet,
  TextArea,
  TextInput,
} from '@omniviewdev/kit';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import {
  inLabels,
  materialOf,
  problemsOf,
  reasonOf,
  sectionsOf,
  startOf,
  withoutSecrets,
  withPlain,
  type Declared,
  type EntryField,
} from './core/entry';
import { warningOf } from './core/formats';
import { applyKind, cardsOf, groupsOf, startsWarning, type Card } from './core/gallery';
import type { IssuerFacts } from './core/issuers';
import type { Row } from './core/types';
import { ENTRY, FORM, GALLERY } from './core/words';
import { Gallery } from './Gallery';
import type { CredentialsStore } from './store';
import { useHeldDraft } from '../useHeldDraft';

// The form that enters a stored credential, replaces what one holds, or renames it: kit `Sheet`, one `Field` for each field the plugin declares for the type (`GetCredentialDeclarations`), grouped in the kit's sections. A new credential starts with the gallery of kinds
// (`Gallery`): the person chooses what to keep before anything is asked, and the form is that kind's (`applyKind`: its words, examples and sections over the type the plugin declares); a card of an issuer goes to the sheet that makes an issued credential instead. A field is drawn as it
// is declared: a secret in the kit's `SecretInput` (it draws no value and echoes nothing), the rest in a `TextInput`, and a field that takes several lines (a key, a certificate) in a `TextArea`, or, a secret, in `SecretInput` of several lines (it covers the text with bullets and
// keeps it out of the page until Show), each held to the byte limit the type declares and keeping a paste as the field holds it (line endings are LF, as a textarea holds them). What a person types lives in this component's state while the form is open and is sent in the one call
// that keeps it: it goes to no query, no mutation hook, no draft, no log, and the form is no buffer of a secret: once the host refuses, the name and what is not secret stay and the secrets are dropped (the person types them again), another kind starts with nothing typed, and
// Escape in a secret that holds text empties the box and the form with it. What was typed is kept by the field's name in a `Map` (a name is the plugin's text, and `constructor` and `__proto__` are names objects have). Replacing replaces everything a credential holds (the
// host checks the new material against the type as a new credential's), so every secret is entered again, and the fields that are no secret start from what the credential holds (`GetCredentialPlainFields`: the host reads them from its record).

export type EntryMode =
  | { readonly kind: 'create' }
  | { readonly kind: 'replace'; readonly row: Row }
  | { readonly kind: 'rename'; readonly row: Row };

type EntrySheetProps = {
  readonly mode: EntryMode;
  /** The plugins a new credential may be kept for. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  /** What the running plugins declare, as the page read them, and whether every one was asked: the gallery's cards are made of it. */
  readonly declared: (plugin: string) => Declared | undefined;
  readonly declaredAll: boolean;
  /** The read is over and a plugin could not say what it declares: the gallery says so, with the command that asks again. */
  readonly unread: boolean;
  /** The issuers the plugins declare: a card each. */
  readonly issuers: readonly IssuerFacts[];
  readonly store: Pick<
    CredentialsStore,
    'create' | 'declareMissing' | 'declared' | 'plain' | 'rename' | 'replace'
  >;
  /** An issuer's card was gone on with: the page closes this sheet and opens the one that makes an issued credential, with the issuer chosen. */
  readonly onIssued: (issuer: string) => void;
  readonly onClose: () => void;
};

type Step = 'kind' | 'form';

/**
 * What the sheet keeps while the person goes between its two steps: the search, the card and the step. A stored credential is the host's and belongs to no plugin, so the sheet never asks which keeps it: the form is drawn from what the first running plugin that declares the chosen kind's type
 * says of it (a type of the SDK is the same whoever declares it), and what is sent names no plugin but the one the page makes the call from. A card of an issuer carries its plugin, in the sheet that it opens.
 */
export function EntrySheet(props: EntrySheetProps) {
  const { mode, offering, declared, declaredAll, unread, issuers } = props;
  const [query, setQuery] = useState('');
  const [chosen, setChosen] = useState('');
  const [step, setStep] = useState<Step>(mode.kind === 'create' ? 'kind' : 'form');
  const cards = useMemo(
    () => cardsOf({ offering, declared, declaredAll, unread, issuers }),
    [offering, declared, declaredAll, unread, issuers],
  );
  // The card that is chosen, unless a search has left it out.
  const card =
    mode.kind === 'create'
      ? groupsOf(cards, query)
          .flatMap((group) => group.cards)
          .find((candidate) => candidate.value === chosen)
      : undefined;
  const plugin = mode.kind === 'create' ? (card?.plugins[0] ?? '') : mode.row.plugin;
  return (
    <EntryForm
      {...props}
      cards={cards}
      card={card}
      step={step}
      query={query}
      plugin={plugin}
      onQuery={setQuery}
      onChoose={setChosen}
      onStep={setStep}
    />
  );
}

type EntryFormProps = EntrySheetProps & {
  readonly cards: readonly Card[];
  readonly card: Card | undefined;
  readonly step: Step;
  readonly query: string;
  readonly plugin: string;
  readonly onQuery: (query: string) => void;
  readonly onChoose: (value: string) => void;
  readonly onStep: (step: Step) => void;
};

/** The longest label, in bytes, until the host has said. */
const LABEL_BYTES = 256;

/** The lines a field of several lines shows before it scrolls; the person can pull its lower edge to see more. */
const LINES = 6;

/** What a person has typed, when nothing yet. */
const NOTHING_TYPED: ReadonlyMap<string, string> = new Map();

/** How long what a person typed rests before the form says that its shape is not its format's: a value that is still being typed is not told it is wrong at every key. */
const SETTLE_MS = 600;

function EntryForm({
  mode,
  store,
  onClose,
  onIssued,
  cards,
  card,
  step,
  query,
  plugin,
  unread,
  declared: known,
  onQuery,
  onChoose,
  onStep,
}: EntryFormProps) {
  const creating = mode.kind === 'create';
  const row = mode.kind === 'create' ? undefined : mode.row;
  // What the plugin declares for a person to enter. A new credential is made of what the page read for the gallery (the kind that was chosen is one that a running plugin declares), so its form is drawn at once; a replacement or a rename asks the host. `null` is not
  // answered yet, and `undefined` a host that could not say.
  const [read, setRead] = useState<
    { readonly plugin: string; readonly declared: Declared | undefined } | undefined
  >(undefined);
  const declared =
    plugin === ''
      ? null
      : creating
        ? known(plugin)
        : read?.plugin === plugin
          ? read.declared
          : null;
  const [label, setLabel] = useState(mode.kind === 'rename' ? mode.row.label : '');
  const [values, setValues] = useState(NOTHING_TYPED);
  // What was typed a moment ago: the warnings of the formats are said of this, and only for a field that still holds it.
  const [settled, setSettled] = useState(NOTHING_TYPED);
  // What a replacement was filled with from the credential: not the person's.
  const [filled, setFilled] = useState(NOTHING_TYPED);
  useEffect(() => {
    const timer = setTimeout(() => {
      setSettled(values);
    }, SETTLE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [values]);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState<string | undefined>(undefined);
  // Another kind is another set of fields: what was typed for one is not carried to another, so that a secret typed for one kind is not sent for a kind that has a field of the same name.
  const cardValue = card?.value ?? '';
  const [formed, setFormed] = useState(cardValue);
  if (formed !== cardValue) {
    setFormed(cardValue);
    setValues(NOTHING_TYPED);
    setSettled(NOTHING_TYPED);
    setFailure(undefined);
  }

  useEffect(() => {
    // Nothing is read for a plugin that is not chosen yet.
    if (plugin === '' || creating) {
      return undefined;
    }

    let live = true;
    void store.declared(plugin).then((found) => {
      if (live) {
        setRead({ plugin, declared: found });
      }
    });
    return () => {
      live = false;
    };
  }, [creating, plugin, store]);

  const choosingKind = creating && step === 'kind';
  const labelled = mode.kind !== 'replace';
  const withFields = mode.kind !== 'rename';
  const ready = declared ?? undefined;
  const declaredType = ready?.types.find(
    (candidate) => candidate.id === (row === undefined ? (card?.type ?? '') : row.type),
  );
  // A new credential's form is its kind's: the type as the plugin declares it, with the kind's words and sections over it. It is the same object until the plugin's declaration or the kind changes, so what is worked out from it is worked out once.
  const kind = card?.kind;
  const type = useMemo(
    () => (creating && declaredType !== undefined ? applyKind(declaredType, kind) : declaredType),
    [creating, declaredType, kind],
  );
  // What the form holds: what was typed over what a new credential starts a field with.
  const held = creating ? new Map([...startOf(type), ...values]) : values;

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
        setFilled(withPlain(NOTHING_TYPED, replacedType, plain));
      }
    });
    return () => {
      live = false;
    };
  }, [plugin, replacing, replacedType, store]);

  const problems = problemsOf(
    withFields ? type : undefined,
    { label, values: held },
    ready?.maxLabel ?? LABEL_BYTES,
    labelled,
  );
  const started = creating ? new Map(startOf(type)) : filled;
  const typedInto =
    (label !== '' && label !== (mode.kind === 'rename' ? mode.row.label : '')) ||
    [...values].some(([name, value]) => value !== (started.get(name) ?? ''));
  useHeldDraft(
    typedInto
      ? label.trim() === ''
        ? (row?.label ?? ENTRY[mode.kind].title)
        : label.trim()
      : undefined,
  );
  // What the kind says of how each value that has rested begins, and what its format says it looks like: asked once for each value that rests (a check may read 64 KiB), and not at every render, which a key in another field causes as well.
  const warnings = useMemo(
    () =>
      new Map(
        (type?.fields ?? []).flatMap((field): Array<[string, string]> => {
          const text = settled.get(field.name) ?? '';
          const warning =
            text === '' ? undefined : (startsWarning(field, text) ?? warningOf(field.format, text));
          return warning === undefined ? [] : [[field.name, warning]];
        }),
      ),
    [type, settled],
  );
  const sections = withFields ? sectionsOf(type) : [];
  // The first thing to do, in the order the form is drawn: choose the kind, wait for what the plugin declares, then the name and each required field.
  const blocked = choosingKind
    ? card === undefined
      ? GALLERY.choose
      : undefined
    : creating && card === undefined
      ? GALLERY.choose
      : declared === null
        ? ENTRY.reading
        : ready === undefined
          ? ENTRY.unread
          : withFields && type === undefined
            ? creating
              ? ENTRY.noType
              : ENTRY.replace.untyped
            : reasonOf(
                withFields ? type : undefined,
                { label, values: held },
                ready.maxLabel,
                labelled,
              );
  // A line of a key does not fit the narrow sheet: a type with a field of several lines is drawn in the standard one, as the gallery is.
  const several = withFields && type?.fields.some((field) => field.multiline) === true;
  const reading = plugin !== '' && declared === null;
  const usable = ready !== undefined && ready.types.length > 0;
  const nameWords = card?.kind?.name;

  const setValue = (name: string, text: string): void => {
    setValues((current) => new Map(current).set(name, text));
  };

  // A card that is gone on with: an entered kind opens its form, an issuer opens the sheet that makes an issued credential.
  const go = (value: string): void => {
    const target = cards.find((candidate) => candidate.value === value);
    if (target === undefined || target.unavailable !== undefined) {
      return;
    }

    if (target.issuer === undefined) {
      onStep('form');
    } else {
      onIssued(target.issuer.key);
    }
  };

  const submit = (): void => {
    if (pending || blocked !== undefined) {
      return;
    }

    setPending(true);
    setFailure(undefined);
    const draft = { label, values: held };
    const sent =
      mode.kind === 'create' && type !== undefined
        ? store.create(plugin, type.id, label.trim(), materialOf(type, draft))
        : mode.kind === 'replace' && type !== undefined
          ? store.replace(plugin, mode.row.id, materialOf(type, draft))
          : mode.kind === 'rename'
            ? store.rename(plugin, mode.row.id, label.trim())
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

  // What is missing is the reason the command is off; what is there and wrong (too long) is said at its field. A field is its label (the declared one, else its name read as words), a lock where it holds a secret, a line that says what it is for, and the control the declaration asks for: a choice among the values it offers, else its text.
  const fieldOf = (field: EntryField): ReactNode => {
    const text = held.get(field.name) ?? '';
    const problem = text === '' ? undefined : problems.fields.get(field.name);
    // What a value that has rested is held against, how the kind says it begins and what its format says it looks like (`warnings`): a warning, never a refusal (the host's check of the material has the last word), and none while the field is refused for its size.
    const warning =
      text === '' || problem !== undefined || settled.get(field.name) !== text
        ? undefined
        : warnings.get(field.name);
    const limit = field.maxBytes > 0 ? field.maxBytes : undefined;
    const example = field.placeholder === '' ? undefined : field.placeholder;
    // A value that the credential holds and the type does not offer (a replacement starts from what it holds) is offered too, so that the select never says another value than the one that is sent. A field that may be left empty can be returned to empty: its list has an
    // option for it, where a required field's select has a placeholder that cannot be chosen again.
    const offered = field.choices.map((choice) => ({ value: choice.value, label: choice.label }));
    const heldChoices =
      text === '' || offered.some((choice) => choice.value === text)
        ? offered
        : [...offered, { value: text, label: text }];
    const choices = field.required
      ? heldChoices
      : [{ value: '', label: FORM.none }, ...heldChoices];
    const change = (next: string): void => {
      setValue(field.name, next);
    };

    // Escape (or Clear) in a secret empties its box: the form forgets what it held, or the box would look empty and the host would be sent the text.
    const forget = (): void => {
      setValue(field.name, '');
    };

    return (
      <Field
        key={field.name}
        label={field.label}
        required={field.required}
        mark={field.secret ? FORM.secret : undefined}
        help={field.help === '' ? undefined : field.help}
        layout="stacked"
        lane
        message={
          problem !== undefined
            ? { kind: 'error', text: problem }
            : warning === undefined
              ? undefined
              : { kind: 'warning', text: warning }
        }
      >
        {field.secret ? (
          field.multiline ? (
            <SecretInput
              multiline
              presence="unset"
              changed={text !== ''}
              rows={LINES}
              maxBytes={limit}
              onValueChange={change}
              onRevert={forget}
            />
          ) : (
            <SecretInput
              presence="unset"
              changed={text !== ''}
              onValueChange={change}
              onRevert={forget}
            />
          )
        ) : field.multiline ? (
          <TextArea
            mono
            value={text}
            rows={LINES}
            maxBytes={limit}
            placeholder={example}
            onValueChange={change}
          />
        ) : field.choices.length > 0 ? (
          <Select
            value={text}
            onValueChange={change}
            options={choices}
            placeholder={field.required ? (example ?? FORM.choose) : undefined}
          />
        ) : (
          <TextInput value={text} onValueChange={change} placeholder={example} />
        )}
      </Field>
    );
  };

  const cancel = { label: 'Cancel', onSelect: onClose };
  return (
    <Sheet
      title={ENTRY[mode.kind].title}
      icon="key-round"
      size={choosingKind || several ? 'standard' : 'narrow'}
      meta={row === undefined ? (choosingKind ? undefined : card?.title) : row.label}
      onClose={onClose}
      closeDisabledReason={pending ? 'Working' : undefined}
      data-cu-part="entry"
      data-ov-form={choosingKind ? 'gallery' : usable ? 'fields' : undefined}
      footer={
        choosingKind ? (
          <FormActions
            cancel={cancel}
            primary={{
              label: GALLERY.next,
              onSelect: () => {
                go(cardValue);
              },
              disabledReason: blocked,
            }}
          />
        ) : (
          <FormActions
            cancel={cancel}
            secondary={
              creating
                ? [
                    {
                      label: GALLERY.change,
                      onSelect: () => {
                        onStep('kind');
                      },
                    },
                  ]
                : undefined
            }
            primary={{
              label: ENTRY[mode.kind].confirm,
              onSelect: submit,
              busy: pending,
              disabledReason: blocked,
            }}
          />
        )
      }
    >
      {choosingKind ? (
        <>
          {unread ? (
            <Notice
              tone="error"
              actions={
                <Button
                  onClick={() => {
                    void store.declareMissing();
                  }}
                >
                  {GALLERY.retry}
                </Button>
              }
            >
              {GALLERY.unreadNote}
            </Notice>
          ) : null}
          <Gallery
            cards={cards}
            query={query}
            onQuery={onQuery}
            value={cardValue}
            onValue={onChoose}
            onGo={go}
          />
        </>
      ) : (
        <>
          {mode.kind === 'replace' ? <Notice tone="info">{ENTRY.replace.note}</Notice> : null}
          {reading ? <Notice tone="info">{ENTRY.reading}</Notice> : null}
          {declared === undefined ? <Notice tone="error">{ENTRY.unread}</Notice> : null}
          {ready?.types.length === 0 ? <Notice tone="info">{ENTRY.nothing}</Notice> : null}
          {labelled && usable ? (
            <SectionCard title="Credential" level={3} pad>
              <Field
                label={nameWords?.label ?? 'Name'}
                required
                layout="stacked"
                lane
                help={nameWords?.help}
                message={
                  label.trim() !== '' && problems.label !== undefined
                    ? { kind: 'error', text: problems.label }
                    : undefined
                }
              >
                <TextInput
                  autoFocus={creating}
                  value={label}
                  onValueChange={setLabel}
                  placeholder={nameWords?.placeholder}
                />
              </Field>
            </SectionCard>
          ) : null}
          {sections.map((section) => (
            <SectionCard key={section.name} title={section.title} level={3} pad>
              {section.fields.map(fieldOf)}
            </SectionCard>
          ))}
          {failure === undefined ? null : <Notice tone="error">{failure}</Notice>}
        </>
      )}
    </Sheet>
  );
}
