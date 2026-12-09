import { BOUNDS, plain } from './text';
import type { ChangeOutcome, WireDeclarations } from './types';
import { fieldLabel, inSentence, typeTitle } from './titles';
import { DELETE, ENTRY } from './words';

// What a person may enter, read from what the plugin declares (`GetCredentialDeclarations`): the types, each with its fields. A declaration has no label for a field and no display name for a type, so the form titles a type (`titles.ts`: the host's word for a
// canonical one, else its id read as words) and labels a field by its name read as words. What a person types lives in the form's state while it is open, and nowhere else: nothing here keeps, logs or echoes a value.

export type EntryField = {
  readonly name: string;
  /** What a person calls it: its name read as words ("Access key ID"), or the name itself where two fields of the type would read alike. */
  readonly label: string;
  readonly secret: boolean;
  readonly required: boolean;
  readonly multiline: boolean;
  readonly maxBytes: number;
};

export type EntryType = {
  readonly id: string;
  /** What a person calls it: the host's word for a canonical type, else its id read as words. */
  readonly word: string;
  readonly fields: readonly EntryField[];
};

/** A slot of the plugin's connections, by the name the host's calls name it, and the ids of the types it takes exactly. */
export type SlotDeclaration = { readonly name: string; readonly accepts: readonly string[] };

export type Declared = { readonly types: readonly EntryType[]; readonly slots: readonly SlotDeclaration[]; readonly maxLabel: number };

const MAX_TYPES = 64;
const MAX_FIELDS = 32;
/** A connection is bound through at most 32 slots (`credential_attach.go`); the type ids a slot takes are a few. */
const MAX_SLOTS = 32;
/** The most types a slot may accept: the SDK's `MaxTypes` (64), so that a valid slot loses none. */
const MAX_ACCEPTS = 64;
/** The host's longest label, in bytes, for a host that does not say. */
const DEFAULT_LABEL = 256;

const positive = (value: unknown): number => (typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : 0);

/** The slots of a plugin's declarations, bounded and cleaned: no slot without a name, each once, in the order the plugin declares them. */
function slotsOf(wire: WireDeclarations | null | undefined): readonly SlotDeclaration[] {
  const seen = new Set<string>();
  return (wire?.slots ?? []).slice(0, MAX_SLOTS).flatMap((slot): SlotDeclaration[] => {
    const name = plain(slot.name, BOUNDS.slot);
    if (name === '' || seen.has(name)) {
      return [];
    }

    seen.add(name);
    return [{ name, accepts: [...new Set((slot.accepts ?? []).slice(0, MAX_ACCEPTS).map((id) => plain(id, BOUNDS.type)).filter((id) => id !== ''))] }];
  });
}

/** The fields with their labels: each name read as words, and the name itself for the fields whose labels would otherwise be the same, so that no two fields of a form read alike. */
function labelled(fields: ReadonlyArray<Omit<EntryField, 'label'>>): readonly EntryField[] {
  const labels = fields.map((field) => fieldLabel(field.name));
  return fields.map((field, index) => ({ ...field, label: labels.filter((label) => label === labels[index]).length > 1 ? field.name : (labels[index] ?? field.name) }));
}

/**
 * A refusal of the host that names a field says its name in quotes (`The field "access_key_id" is required.`, the sentences of `credential_service_errors.go`): a person reads what the form draws, the field's label. Only a name that the
 * type declares is changed, at every mention of it, and a field that is its own label (two fields whose labels would read alike keep their names) is said as the host said it.
 */
export function inLabels(text: string, fields: readonly EntryField[]): string {
  return fields.reduce((said, field) => (field.label === field.name ? said : said.replaceAll(`"${field.name}"`, () => `"${field.label}"`)), text);
}

/** The types and the slots of a plugin's declarations, bounded and cleaned: no type, field or slot without a name, a bounded count of each. A plugin that is not loaded or declares nothing has none. */
export function declaredOf(wire: WireDeclarations | null | undefined): Declared {
  const types = (wire?.types ?? []).slice(0, MAX_TYPES).flatMap((type): EntryType[] => {
    const id = plain(type.id, BOUNDS.type);
    if (id === '') {
      return [];
    }

    const fields = (type.fields ?? []).slice(0, MAX_FIELDS).flatMap((field): Array<Omit<EntryField, 'label'>> => {
      const name = plain(field.name, BOUNDS.slot);
      return name === '' ? [] : [{ name, secret: field.secret, required: field.required, multiline: field.multiline, maxBytes: positive(field.maxBytes) }];
    });
    return [{ id, word: typeTitle(id), fields: labelled(fields) }];
  });
  return { types, slots: slotsOf(wire), maxLabel: positive(wire?.maxLabelBytes) || DEFAULT_LABEL };
}

/** What a person typed: the label, and the text of each field by its name. A `Map`, because a field's name is the plugin's text and `constructor`, `toString` and `__proto__` are names an object already has. */
export type Draft = { readonly label: string; readonly values: ReadonlyMap<string, string> };

/** What is wrong with a draft, in short "Problem. Fix." lines: for the label, and for each field by its name. A value is never in a message. */
export type Problems = { readonly label: string | undefined; readonly fields: ReadonlyMap<string, string> };

const encoder = new TextEncoder();
const bytesOf = (text: string): number => encoder.encode(text).length;

export const hasProblems = (problems: Problems): boolean => problems.label !== undefined || problems.fields.size > 0;

/** One thing wrong with a draft: where (the label, or a field by its name), what (nothing entered, or more than the host keeps) and the limit in bytes. */
type Wrong = { readonly at: string | undefined; readonly kind: 'missing' | 'long'; readonly limit: number };

/** What is wrong with a draft, in the order the form draws it: the label, then each field. The host's rules, asked before anything is sent: a label of 1 byte to the host's longest (when the form has one), each required field present, no field longer than the type allows. */
function wrongWith(type: EntryType | undefined, draft: Draft, maxLabel: number, labelled: boolean): Wrong[] {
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
export function problemsOf(type: EntryType | undefined, draft: Draft, maxLabel: number, labelled: boolean): Problems {
  const fields = new Map<string, string>();
  let label: string | undefined;
  for (const { at, kind, limit } of wrongWith(type, draft, maxLabel, labelled)) {
    const text = kind === 'missing' ? (at === undefined ? 'Required. Name it.' : 'Required. Enter a value.') : `Too long. Use ${String(limit)} bytes or fewer.`;
    if (at === undefined) {
      label = text;
    } else {
      fields.set(at, text);
    }
  }

  return { label, fields };
}

/** The first thing a person has to do before the form can be sent, in one short sentence, or nothing when the draft is fine: the reason its command is off. */
export function reasonOf(type: EntryType | undefined, draft: Draft, maxLabel: number, labelled: boolean): string | undefined {
  const first = wrongWith(type, draft, maxLabel, labelled)[0];
  if (first === undefined) {
    return undefined;
  }

  if (first.at === undefined) {
    return first.kind === 'missing' ? ENTRY.reason.name : ENTRY.reason.nameLong;
  }

  const label = type?.fields.find((field) => field.name === first.at)?.label ?? first.at;
  return first.kind === 'missing' ? ENTRY.reason.field(inSentence(label)) : ENTRY.reason.long(label);
}

/** The material of a draft: the text of each declared field that has a value, as it was typed, as members of the object the host is sent (a field named `__proto__` is an own member of it, not its prototype). */
export function materialOf(type: EntryType, draft: Draft): Record<string, string> {
  return Object.fromEntries(type.fields.flatMap((field) => {
    const value = draft.values.get(field.name) ?? '';
    return value === '' ? [] : [[field.name, value]];
  }));
}

/** What a person typed, without the secret fields of the type: what the form keeps once the host refused it. A refusal is no reason to keep a secret in the page, and the person types it again. */
export function withoutSecrets(values: ReadonlyMap<string, string>, type: EntryType | undefined): ReadonlyMap<string, string> {
  const secret = new Set((type?.fields ?? []).filter((field) => field.secret).map((field) => field.name));
  return new Map([...values].filter(([name]) => !secret.has(name)));
}

/** What the host answered as the values of the plain fields, by name: text, and not empty. */
export function plainOf(wire: Readonly<Record<string, string | undefined>>): ReadonlyMap<string, string> {
  return new Map(Object.entries(wire).flatMap(([name, value]) => (typeof value === 'string' && value !== '' ? [[name, value]] : [])));
}

/**
 * What the form that replaces a credential starts from: what the host holds of the fields the type declares no secret, under what a person has typed already, which stays. A field that the type declares a secret, or does not declare, is never taken, whatever the host
 * answered: the page does not rely on the host to leave a secret out of what it shows.
 */
export function withPlain(values: ReadonlyMap<string, string>, type: EntryType | undefined, plain: ReadonlyMap<string, string>): ReadonlyMap<string, string> {
  const taken = (type?.fields ?? []).flatMap((field): Array<[string, string]> => {
    const value = plain.get(field.name);
    return field.secret || value === undefined ? [] : [[field.name, value]];
  });
  return new Map([...taken, ...values]);
}

/** The longest a credential's name is in the line of a confirmation: the line stays short whatever a person called it, and the list has the name whole. */
const NAME_LINE = 60;

/** What the window says once the host made a change to a credential that was entered (a new one, replaced values, a new name, a deletion): a title, and the credential's name as the line. A name the page does not have (a record it cannot read has none) leaves the line empty. */
export function savedOutcome(verb: 'create' | 'replace' | 'rename' | 'delete', name: string | undefined): ChangeOutcome {
  const title = verb === 'delete' ? DELETE.done : ENTRY[verb].done;
  return { severity: 'success', title, line: name === undefined ? '' : plain(name, NAME_LINE) };
}
