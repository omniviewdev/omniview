import { BOUNDS, exactly, plain } from './text';
import type { ChangeOutcome, WireChoice, WireDeclarations, WireType } from './types';
import { fieldLabel, inSentence, typeTitle } from './titles';
import { DELETE, ENTRY, FORM } from './words';

// What a person may enter, read from what the plugin declares (`GetCredentialDeclarations`): the types, each with its fields and the words a form shows for them (`credential.presentation.v1`). The words come from the first of three places: what the
// declaration says (the SDK's English for a canonical type, the plugin's own for the rest, cleaned and bounded here as every text of a plugin's is), else this page's own (`titles.ts`: its table for the host's types, else the id of a type or the name of a field read
// as words). What a person types lives in the form's state while it is open, and nowhere else: nothing here keeps, logs or echoes a value.

/** A value a person may pick for a field, with the name the form shows for it. */
export type EntryChoice = { readonly value: string; readonly label: string };

export type EntryField = {
  readonly name: string;
  /** What a person calls it: the declared label, else its name read as words ("Access key ID"), or the name itself where two fields of the type would read alike. */
  readonly label: string;
  readonly secret: boolean;
  readonly required: boolean;
  readonly multiline: boolean;
  readonly maxBytes: number;
  /** One line that says what to enter, or empty. */
  readonly help: string;
  /** An example of a value, or empty: shown where the field is empty and never sent. */
  readonly placeholder: string;
  /** The name of the section of the type that the field is in, or empty. */
  readonly group: string;
  /** What the form starts the field with: never for a secret or a multiline field, whatever the host said. */
  readonly initial: string;
  /** The format the field declares (the SDK's vocabulary: `aws-access-key-id`, `pem-certificate-chain`), or empty: what a value looks like, which the form checks as a warning. */
  readonly format: string;
  /** What the value must begin with, held as a warning: only a kind of the catalog (`kinds.ts`) says it, and its line says what is wrong and what to do. */
  readonly starts?: { readonly with: readonly string[]; readonly say: string } | undefined;
  /** From 1, puts the field before those of its section that have none; 0 is none. */
  readonly order: number;
  /** The values the form offers for the field, none for a secret or a multiline field, whatever the host said. */
  readonly choices: readonly EntryChoice[];
};

/** A section of the form of a type, in the order a form shows it. */
export type EntryGroup = {
  readonly name: string;
  readonly title: string;
  readonly collapsed: boolean;
};

export type EntryType = {
  readonly id: string;
  /** What a person calls it: the declared title, else the host's word for a canonical type, else its id read as words. */
  readonly word: string;
  /** One line that says what it is for, or empty. */
  readonly description: string;
  /** Whose words they are: the plugin's own (a form says which plugin beside them), or the SDK's. */
  readonly origin: 'plugin' | 'core';
  /** The plugin that declares a plugin's type, by its id; empty for the SDK's. */
  readonly owner: string;
  /** The category and the glyph the plugin declares for it (a category of the SDK's closed list, a name of the kit's glyphs), or empty: how the gallery groups and draws a type that no kind of the catalog is for. */
  readonly category: string;
  readonly icon: string;
  readonly groups: readonly EntryGroup[];
  readonly fields: readonly EntryField[];
};

/**
 * A slot of the plugin's connections, by the name the host's calls name it, and the ids of the types it takes exactly, with the words its plugin declares for it (`credential.presentation.v1`): what a person calls it (its name where the plugin states no title) and one line that
 * says what it is for, or empty. The name is what the host is asked by; the title is only ever drawn.
 */
export type SlotDeclaration = {
  readonly name: string;
  readonly accepts: readonly string[];
  readonly title: string;
  readonly description: string;
};

export type Declared = {
  readonly types: readonly EntryType[];
  readonly slots: readonly SlotDeclaration[];
  readonly maxLabel: number;
};

const MAX_TYPES = 64;
const MAX_FIELDS = 32;
/** A connection is bound through at most 32 slots (`credential_attach.go`); the type ids a slot takes are a few. */
const MAX_SLOTS = 32;
/** The most types a slot may accept: the SDK's `MaxTypes` (64), so that a valid slot loses none. */
const MAX_ACCEPTS = 64;
/** The host's longest label, in bytes, for a host that does not say. */
const DEFAULT_LABEL = 256;

const positive = (value: unknown): number =>
  typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : 0;

/** The slots of a plugin's declarations, bounded and cleaned: no slot without a name, each once, in the order the plugin declares them. */
function slotsOf(wire: WireDeclarations | null | undefined): readonly SlotDeclaration[] {
  const seen = new Set<string>();
  return (wire?.slots ?? []).slice(0, MAX_SLOTS).flatMap((slot): SlotDeclaration[] => {
    const name = plain(slot.name, BOUNDS.slot);
    if (name === '' || seen.has(name)) {
      return [];
    }

    seen.add(name);
    return [
      {
        name,
        accepts: [
          ...new Set(
            (slot.accepts ?? [])
              .slice(0, MAX_ACCEPTS)
              .map((id) => plain(id, BOUNDS.type))
              .filter((id) => id !== ''),
          ),
        ],
        title: plain(slot.title, SAY.title) || name,
        description: plain(slot.description, SAY.description),
      },
    ];
  });
}

/** The bounds of what a plugin may declare for a person to read, which are the SDK's (`credential.presentation.v1`): the page keeps the same, and cuts what is beyond them. */
export const SAY = {
  title: 64,
  label: 64,
  description: 256,
  help: 256,
  placeholder: 128,
  initial: 256,
  value: 128,
  group: 64,
} as const;
export const MAX_CHOICES = 32;
const MAX_GROUPS = 8;

/**
 * No two fields of a form read alike: a field whose label another field has too keeps its name for a label, and the labels that leaves are asked again, until no two are the same (a name that is another field's label is no way out of a clash). A field whose label is its
 * name is left as it is: it has no other to keep.
 */
function distinct(fields: readonly EntryField[]): readonly EntryField[] {
  const next = fields.map((field) =>
    field.label !== field.name &&
    fields.some((other) => other !== field && other.label === field.label)
      ? { ...field, label: field.name }
      : field,
  );
  return next.some((field, index) => field !== fields[index]) ? distinct(next) : fields;
}

/**
 * A refusal of the host that names a field says its name in quotes (`The field "access_key_id" is required.`, the sentences of `credential_service_errors.go`): a person reads what the form draws, the field's label. Only a name that the type declares is changed,
 * at every mention of it, and a field that is its own label (two fields whose labels would read alike keep their names) is said as the host said it. The sentence is read once: a label that is the name of another field is not changed again into that field's label.
 */
export function inLabels(text: string, fields: readonly EntryField[]): string {
  const said = new Map(
    fields
      .filter((field) => field.label !== field.name)
      .map((field): [string, string] => [`"${field.name}"`, `"${field.label}"`]),
  );
  if (said.size === 0) {
    return text;
  }

  const quoted = new RegExp(
    [...said.keys()].map((name) => name.replace(/[.*+?^${}()|[\]\\]/gu, '\\$&')).join('|'),
    'gu',
  );
  return text.replace(quoted, (found) => said.get(found) ?? found);
}

/** The values a person may pick for a field or a parameter, each with the name a form shows for it: the name bounded and cleaned, the value as the plugin declared it (it is what the plugin is sent), and none without a value. */
export function choicesOf(wire: readonly WireChoice[] | null | undefined): readonly EntryChoice[] {
  return (wire ?? []).slice(0, MAX_CHOICES).flatMap((choice): EntryChoice[] => {
    const value = exactly(choice.value, SAY.value);
    return value === ''
      ? []
      : [{ value, label: plain(choice.label, SAY.label) || plain(value, SAY.value) }];
  });
}

function fieldsOf(fields: WireType['fields'] | null | undefined): readonly EntryField[] {
  return distinct(
    (fields ?? []).slice(0, MAX_FIELDS).flatMap((field): EntryField[] => {
      const name = plain(field.name, BOUNDS.slot);
      if (name === '') {
        return [];
      }

      // A default and choices belong to a control that a secret or a multiline field has not: the page keeps none for one, whatever it was told.
      const plainField = !field.secret && !field.multiline;
      const choices = plainField ? choicesOf(field.choices) : [];
      return [
        {
          name,
          label: plain(field.label, SAY.label) || fieldLabel(name),
          secret: field.secret,
          required: field.required,
          multiline: field.multiline,
          maxBytes: positive(field.maxBytes),
          help: plain(field.help, SAY.help),
          placeholder: plain(field.placeholder, SAY.placeholder),
          group: plain(field.group, SAY.group),
          initial: plainField ? exactly(field.default, SAY.initial) : '',
          order: positive(field.order),
          choices,
          format: plain(field.format, BOUNDS.type),
        },
      ];
    }),
  );
}

/** The types and the slots of a plugin's declarations, bounded and cleaned: no type, field or slot without a name, a bounded count of each. A plugin that is not loaded or declares nothing has none. */
export function declaredOf(wire: WireDeclarations | null | undefined): Declared {
  const types = (wire?.types ?? []).slice(0, MAX_TYPES).flatMap((type): EntryType[] => {
    const id = plain(type.id, BOUNDS.type);
    if (id === '') {
      return [];
    }

    const seen = new Set<string>();
    const groups = (type.groups ?? []).slice(0, MAX_GROUPS).flatMap((group): EntryGroup[] => {
      const name = plain(group.name, SAY.group);
      if (name === '' || seen.has(name)) {
        return [];
      }

      seen.add(name);
      return [{ name, title: plain(group.title, SAY.title) || name, collapsed: group.collapsed }];
    });
    // Whose words they are: the host says (`origin`); a type that it does not say is read as a plugin's, so that a form never hides who declared what it shows.
    const origin = type.origin === 'core' ? 'core' : 'plugin';
    return [
      {
        id,
        word: plain(type.title, SAY.title) || typeTitle(id),
        description: plain(type.description, SAY.description),
        origin,
        owner:
          origin === 'core'
            ? ''
            : plain(type.owner, BOUNDS.plugin) || plain(wire?.plugin, BOUNDS.plugin),
        category: plain(type.category, BOUNDS.type),
        icon: plain(type.icon, BOUNDS.type),
        groups,
        fields: fieldsOf(type.fields),
      },
    ];
  });
  return { types, slots: slotsOf(wire), maxLabel: positive(wire?.maxLabelBytes) || DEFAULT_LABEL };
}

/** What a form starts a type with: the default of each field that has one, by the field's name. */
export function startOf(type: EntryType | undefined): ReadonlyMap<string, string> {
  return new Map(
    (type?.fields ?? [])
      .filter((field) => field.initial !== '')
      .map((field): [string, string] => [field.name, field.initial]),
  );
}

/** A section of the form as it is drawn: a title, and its fields in the order a person reads them. The name tells the sections of a form apart. */
export type EntrySection = {
  readonly name: string;
  readonly title: string;
  readonly collapsed: boolean;
  readonly fields: readonly EntryField[];
};

/**
 * The fields of a type in the sections a form shows them in. A type that declares sections: the fields that name none of them first, then each section in the order the type declares them. A type that declares none: what must be entered, then what may be left
 * empty. Within a section the fields that state an order come first, the lowest first, and the others follow in the order they were declared (a base's before a subtype's, which is how the host lists them). A section with no field is not drawn.
 */
export function sectionsOf(type: EntryType | undefined): readonly EntrySection[] {
  const fields = type?.fields ?? [];
  const groups = type?.groups ?? [];
  const inOrder = (these: readonly EntryField[]): readonly EntryField[] => [
    ...these.filter((field) => field.order > 0).sort((a, b) => a.order - b.order),
    ...these.filter((field) => field.order === 0),
  ];
  if (groups.length === 0) {
    const entered = fields.filter((field) => field.required);
    return [
      { name: '', title: FORM.values, collapsed: false, fields: inOrder(entered) },
      {
        name: 'optional',
        title: entered.length === 0 ? FORM.values : FORM.optional,
        collapsed: false,
        fields: inOrder(fields.filter((field) => !field.required)),
      },
    ].filter((section) => section.fields.length > 0);
  }

  const named = new Set(groups.map((group) => group.name));
  return [
    {
      name: '',
      title: FORM.values,
      collapsed: false,
      fields: inOrder(fields.filter((field) => !named.has(field.group))),
    },
    ...groups.map((group) => ({
      ...group,
      fields: inOrder(fields.filter((field) => field.group === group.name)),
    })),
  ].filter((section) => section.fields.length > 0);
}

/**
 * Whose a type is, in the words that stand beside its title where a person chooses it: built in, or a plugin's, by the plugin's name where the form knows it (else its id). A plugin may title its own type as it likes, so what a title says is never what says whose it is:
 * a type that a plugin calls "AWS credentials" is not read as the built-in one.
 */
export function originOf(
  type: EntryType,
  plugins: ReadonlyArray<{ readonly id: string; readonly name: string }>,
): string {
  return type.origin === 'core'
    ? ENTRY.origin.core
    : ENTRY.origin.plugin(plugins.find((plugin) => plugin.id === type.owner)?.name ?? type.owner);
}

/** What a person typed: the label, and the text of each field by its name. A `Map`, because a field's name is the plugin's text and `constructor`, `toString` and `__proto__` are names an object already has. */
export type Draft = { readonly label: string; readonly values: ReadonlyMap<string, string> };

/** What is wrong with a draft, in short "Problem. Fix." lines: for the label, and for each field by its name. A value is never in a message. */
export type Problems = {
  readonly label: string | undefined;
  readonly fields: ReadonlyMap<string, string>;
};

const encoder = new TextEncoder();
const bytesOf = (text: string): number => encoder.encode(text).length;

export const hasProblems = (problems: Problems): boolean =>
  problems.label !== undefined || problems.fields.size > 0;

/** One thing wrong with a draft: where (the label, or a field by its name), what (nothing entered, or more than the host keeps) and the limit in bytes. */
type Wrong = {
  readonly at: string | undefined;
  readonly kind: 'missing' | 'long';
  readonly limit: number;
};

/** What is wrong with a draft, in the order the form draws it: the label, then each field. The host's rules, asked before anything is sent: a label of 1 byte to the host's longest (when the form has one), each required field present, no field longer than the type allows. */
function wrongWith(
  type: EntryType | undefined,
  draft: Draft,
  maxLabel: number,
  labelled: boolean,
): Wrong[] {
  const wrong: Wrong[] = [];
  const label = draft.label.trim();
  if (labelled) {
    if (label === '') {
      wrong.push({ at: undefined, kind: 'missing', limit: 0 });
    } else if (bytesOf(label) > maxLabel) {
      wrong.push({ at: undefined, kind: 'long', limit: maxLabel });
    }
  }

  for (const field of type?.fields ?? []) {
    const value = draft.values.get(field.name) ?? '';
    if (field.required && value === '') {
      wrong.push({ at: field.name, kind: 'missing', limit: 0 });
    } else if (field.maxBytes > 0 && bytesOf(value) > field.maxBytes) {
      wrong.push({ at: field.name, kind: 'long', limit: field.maxBytes });
    }
  }

  return wrong;
}

/**
 * What is wrong with a draft, in short "Problem. Fix." lines, by where it is: the label, and each field by its name. The host's rules, asked before anything is sent; the host checks the same again and has the last word.
 * `type` is absent for a rename, which has no fields.
 */
export function problemsOf(
  type: EntryType | undefined,
  draft: Draft,
  maxLabel: number,
  labelled: boolean,
): Problems {
  const fields = new Map<string, string>();
  let label: string | undefined;
  for (const { at, kind, limit } of wrongWith(type, draft, maxLabel, labelled)) {
    const text =
      kind === 'missing'
        ? at === undefined
          ? 'Required. Name it.'
          : 'Required. Enter a value.'
        : `Too long. Use ${String(limit)} bytes or fewer.`;
    if (at === undefined) {
      label = text;
    } else {
      fields.set(at, text);
    }
  }

  return { label, fields };
}

/** The first thing a person has to do before the form can be sent, in one short sentence, or nothing when the draft is fine: the reason its command is off. */
export function reasonOf(
  type: EntryType | undefined,
  draft: Draft,
  maxLabel: number,
  labelled: boolean,
): string | undefined {
  const first = wrongWith(type, draft, maxLabel, labelled)[0];
  if (first === undefined) {
    return undefined;
  }

  if (first.at === undefined) {
    return first.kind === 'missing' ? ENTRY.reason.name : ENTRY.reason.nameLong;
  }

  const label = type?.fields.find((field) => field.name === first.at)?.label ?? first.at;
  return first.kind === 'missing'
    ? ENTRY.reason.field(inSentence(label))
    : ENTRY.reason.long(label);
}

/** The material of a draft: the text of each declared field that has a value, as it was typed, as members of the object the host is sent (a field named `__proto__` is an own member of it, not its prototype). */
export function materialOf(type: EntryType, draft: Draft): Record<string, string> {
  return Object.fromEntries(
    type.fields.flatMap((field) => {
      const value = draft.values.get(field.name) ?? '';
      return value === '' ? [] : [[field.name, value]];
    }),
  );
}

/** What a person typed, without the secret fields of the type: what the form keeps once the host refused it. A refusal is no reason to keep a secret in the page, and the person types it again. */
export function withoutSecrets(
  values: ReadonlyMap<string, string>,
  type: EntryType | undefined,
): ReadonlyMap<string, string> {
  const secret = new Set(
    (type?.fields ?? []).filter((field) => field.secret).map((field) => field.name),
  );
  return new Map([...values].filter(([name]) => !secret.has(name)));
}

/** What the host answered as the values of the plain fields, by name: text, and not empty. */
export function plainOf(
  wire: Readonly<Record<string, string | undefined>>,
): ReadonlyMap<string, string> {
  return new Map(
    Object.entries(wire).flatMap(([name, value]) =>
      typeof value === 'string' && value !== '' ? [[name, value]] : [],
    ),
  );
}

/**
 * What the form that replaces a credential starts from: what the host holds of the fields the type declares no secret, under what a person has typed already, which stays. A field that the type declares a secret, or does not declare, is never taken, whatever the host
 * answered: the page does not rely on the host to leave a secret out of what it shows.
 */
export function withPlain(
  values: ReadonlyMap<string, string>,
  type: EntryType | undefined,
  plain: ReadonlyMap<string, string>,
): ReadonlyMap<string, string> {
  const taken = (type?.fields ?? []).flatMap((field): Array<[string, string]> => {
    const value = plain.get(field.name);
    return field.secret || value === undefined ? [] : [[field.name, value]];
  });
  return new Map([...taken, ...values]);
}

/** The longest a credential's name is in the line of a confirmation: the line stays short whatever a person called it, and the list has the name whole. */
const NAME_LINE = 60;

/** What the window says once the host made a change to a credential that was entered (a new one, replaced values, a new name, a deletion): a title, and the credential's name as the line. A name the page does not have (a record it cannot read has none) leaves the line empty. */
export function savedOutcome(
  verb: 'create' | 'replace' | 'rename' | 'delete',
  name: string | undefined,
): ChangeOutcome {
  const title = verb === 'delete' ? DELETE.done : ENTRY[verb].done;
  return { severity: 'success', title, line: name === undefined ? '' : plain(name, NAME_LINE) };
}
