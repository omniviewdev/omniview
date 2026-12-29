// The schema form's field model: what a caller may say of its fields, and the one step that reads it. No React and no DOM.
//
// What the caller gives is untrusted: a schema that a cluster or a plugin wrote reaches the form, and a plugin page shares the window's realm, so a value may be
// any JavaScript object. The form reads the model once, in `admitModel`, into plain data of its own within fixed budgets, and nothing after that step touches the
// caller's objects. Admission reads own enumerable data members only: a getter is refused and never runs, no inherited member is read, no iterator runs, and an
// inconsistent shape is refused with a sentence, never narrowed. A Proxy runs its traps when it is read (no read of a Proxy can avoid them); a trap that throws
// is a refusal. The text a caller wrote is drawn through `lineText`: a control or bidi formatting character is its escape. The draft and the errors are read in
// `./draft`, by the same rules.
import { lineText, pointerOf } from '../ObjectTree/model';

/** A value a field can be set to or tested against. */
export type FormScalar = string | number | boolean | null;

/** Where a value is in the draft: a member name for each object it goes through (a string), an index for each list (a number). */
export type FormPath = ReadonlyArray<string | number>;

/** The type words a field may carry: the JSON Schema words, and nothing else. */
export type FormFieldType =
  | 'string'
  | 'integer'
  | 'number'
  | 'boolean'
  | 'object'
  | 'array'
  | 'null';

/**
 * One test of the draft: the value at `path` (from the top of the draft) is one of `equals`, or is there or not there (`present`). A test says exactly one of
 * the two.
 */
export type FormClause =
  | {
      readonly path: FormPath;
      readonly equals: readonly FormScalar[];
      readonly present?: undefined;
    }
  | { readonly path: FormPath; readonly present: boolean; readonly equals?: undefined };

/** A way a conditional field applies: every one of its tests holds. */
export type FormCondition = { readonly when: readonly FormClause[] };

/** What a field says of itself. Every member is optional. */
export type SchemaFormItem = {
  /** The visible name. Without it the field's name is the label. */
  readonly label?: string | undefined;
  /** The type words of the field. `null` among them is not offered: a field cannot be set to null here. */
  readonly types?: readonly FormFieldType[] | undefined;
  /**
   * A format word of the schema. `textarea` and `multiline` make a text field of several lines; `line` one of a single line that keeps a pasted line break. `integer` on a text is a whole number that the draft keeps as its text, so that nothing rounds it: the field has steppers. No other word changes
   * the control.
   */
  readonly format?: string | undefined;
  /** The bounds of a text that is a whole number (`format`). Where both are there and near each other, a slider stands under its field once it has a value. */
  readonly minimum?: number | undefined;
  readonly maximum?: number | undefined;
  /** The values the field may have. At most `SCHEMA_FORM_BUDGETS.choices`. */
  readonly enum?: readonly FormScalar[] | undefined;
  /** The field must have a value: a mark after its name, and a submit with none is held back. */
  readonly required?: boolean | undefined;
  /** The field is not the person's to change: it is not drawn at all. */
  readonly readOnly?: boolean | undefined;
  /**
   * The field is a value the host never shows back (a secret), and so is every field under it: a text is a secret input, any other value is not edited here,
   * and a list of secrets is not edited here. A default under it is never drawn or kept.
   */
  readonly writeOnly?: boolean | undefined;
  /** The field is going away: a word after its name. */
  readonly deprecated?: boolean | undefined;
  /** What the server uses when the field is not set. Drawn as the placeholder of the field and never applied: the draft has no value until one is typed. */
  readonly default?: FormScalar | undefined;
  /** What the field is for. */
  readonly description?: string | undefined;
  /** `conditional`: the field is drawn only while one of its `conditions` holds. Absent or `unconditional`: always drawn. */
  readonly applicability?: 'unconditional' | 'conditional' | undefined;
  /** The ways a conditional field applies; any one is enough. A conditional field has at least one, an unconditional field has none. */
  readonly conditions?: readonly FormCondition[] | undefined;
  /** The members of an object. */
  readonly children?: readonly SchemaFormField[] | undefined;
  /** The elements of a list. */
  readonly items?: SchemaFormItem | undefined;
  /**
   * The value of a member the object does not name (`additionalProperties`): the object also takes members by name, each a row of a name and a value, added and
   * removed by the person. A name is checked: not empty, not one of the object's fields, not used twice. The value is one value: text, a number, a choice, or
   * (with no type) any JSON value. Under a write-only field the members by name are not edited.
   */
  readonly additional?: SchemaFormItem | undefined;
};

/** A field of an object: its member name and what it says of itself. */
export type SchemaFormField = SchemaFormItem & {
  /** The member name: the field's place in the draft and in a JSON Pointer. Unique among its siblings. */
  readonly name: string;
};

/** How much of each caller's object the form reads. Past a budget, the object is refused whole, never cut. */
export type SchemaFormBudgets = {
  /** The most fields in the model. */
  readonly fields: number;
  /** The most levels of fields below the top. */
  readonly depth: number;
  /** The most characters (UTF-16 code units) of labels, descriptions, names and choices read from the model, all together. */
  readonly text: number;
  /** The most values in the enum of a field. */
  readonly choices: number;
  /** The most conditions on a field. */
  readonly conditions: number;
  /** The most tests in a condition. */
  readonly clauses: number;
  /** The most values in the `equals` of a test. */
  readonly equals: number;
  /** The most segments in the path of a test. */
  readonly segments: number;
  /** The most values (members and elements) the draft holds. */
  readonly nodes: number;
  /** The most levels of the draft. */
  readonly valueDepth: number;
  /** The most characters of the draft's names and texts, all together. */
  readonly valueText: number;
  /** The most errors drawn; the rest are counted. */
  readonly errors: number;
  /** The most fields the form draws for a model and a draft together, each element of a list counted with what it holds. Past it the form is refused. */
  readonly controls: number;
};

/**
 * The budgets of `SchemaForm`: 5,000 fields, 32 levels and 1,048,576 characters of model text, 256 choices; a draft of 50,000 values, 64 levels and 2,097,152
 * characters; 256 errors; 5,000 fields drawn.
 */
export const SCHEMA_FORM_BUDGETS: SchemaFormBudgets = Object.freeze({
  fields: 5000,
  depth: 32,
  text: 1_048_576,
  choices: 256,
  conditions: 16,
  clauses: 8,
  equals: 32,
  segments: 64,
  nodes: 50_000,
  valueDepth: 64,
  valueText: 2_097_152,
  errors: 256,
  controls: 5000,
});

/** The most characters of a label or a name a field draws; a longer one ends in the clip mark. */
export const LABEL_AT = 120;
/** The most characters of a description the form keeps. */
export const DESCRIPTION_AT = 1024;
/** The most characters of a placeholder. */
export const PLACEHOLDER_AT = 80;

const NAME_MAX = 256;
const FORMAT_MAX = 64;
/** The most characters of a name in a sentence of refusal. */
const NAME_AT = 64;
const TYPES: ReadonlySet<string> = new Set([
  'string',
  'integer',
  'number',
  'boolean',
  'object',
  'array',
  'null',
]);

/** What a field is drawn as. `json`: a field with no type takes any JSON value, typed as JSON text and checked as it is typed. */
export type FieldControl =
  | 'text'
  | 'number'
  | 'choice'
  | 'secret'
  | 'json'
  | 'group'
  | 'list'
  | 'unsupported';

/** One choice of a field, as drawn. */
export type Choice = { readonly value: FormScalar; readonly label: string };

/** The shape a field's current value must have for the form to edit it. */
export type FieldKind = 'string' | 'number' | 'choice' | 'json' | 'object' | 'array';

/** A field as the form holds it: made once by `admitModel` from the caller's object, and never changed. */
export type FieldNode = {
  /** Unique in the model: its place in the order the fields were read. */
  readonly id: number;
  /** The member name; `undefined` for the element of a list. */
  readonly name: string | undefined;
  /** The label, as one line with its escapes. */
  readonly label: string;
  readonly description: string | undefined;
  readonly control: FieldControl;
  /** Why the form cannot edit the field (`unsupported` only). */
  readonly reason: string | undefined;
  /** A number control that takes whole numbers only. */
  readonly integer: boolean;
  /** A text control whose text is a whole number (`format`), with its bounds. */
  readonly numeral: boolean;
  readonly minimum: number | undefined;
  readonly maximum: number | undefined;
  /** A choice that is a plain yes or no. */
  readonly boolean: boolean;
  /** A text control of several lines. */
  readonly multiline: boolean;
  /** One line in use: Enter is the form's, and a pasted line break is still kept. */
  readonly oneLine: boolean;
  /** A secret whose stored value the draft was made without. */
  readonly withheld?: boolean;
  /** The values a `choice` can take. */
  readonly choices: readonly Choice[] | undefined;
  readonly kind: FieldKind | undefined;
  /** The schema allows null: a current value of null is one the form can show (as nothing) and replace. */
  readonly nullable: boolean;
  readonly required: boolean;
  readonly deprecated: boolean;
  /** The default as the placeholder's text, one line; never for a write-only field. */
  readonly placeholder: string | undefined;
  /** How a conditional field applies: any of these, each one all of its tests. `undefined`: always. */
  readonly conditions: ReadonlyArray<readonly FormClause[]> | undefined;
  /** The drawn members of an object, in the model's order. */
  readonly kids: readonly FieldNode[];
  /** The element of a list. */
  readonly item: FieldNode | undefined;
  /** The conditional fields at or below this one: what decides whether this field's subtree changes shape. */
  readonly conditional: readonly FieldNode[];
  /** The field is write-only, or under one: its value never reaches the document, and an error on it is not drawn as the caller wrote it. */
  readonly secret: boolean;
  /** The fields this one draws when its lists are empty: itself and what it holds. */
  readonly weight: number;
  /** The value of a member an object does not name: the object takes members by name. */
  readonly extra: FieldNode | undefined;
  /** The names of every field of an object, drawn or not: a member of the draft by one of them is never a member by name. */
  readonly named: readonly string[];
};

/** Where the write-only fields are, drawn or not, by name (and any element of a list): an error at or under one is never drawn as written. */
export type SecretPaths = {
  readonly secret: boolean;
  readonly names: ReadonlyMap<string, SecretPaths>;
  /** The element of a list: any index. */
  readonly element: SecretPaths | undefined;
};

/** The model as the form holds it: the drawn fields at the top, and every conditional field. */
export type FormModel = {
  readonly nodes: readonly FieldNode[];
  readonly conditional: readonly FieldNode[];
  /** The fields read, drawn or not. */
  readonly count: number;
  /** The value of a member of the top that no field names: the top takes members by name. */
  readonly extra: FieldNode | undefined;
  /** The names of every field at the top, drawn or not. */
  readonly named: readonly string[];
  /** The write-only fields, drawn or not: a write-only object with nothing to draw is still where a secret is. */
  readonly secrets: SecretPaths;
};

export type ModelResult = { readonly model: FormModel } | { readonly refusal: string };

export class Refusal extends Error {}

export type Source = Readonly<Record<PropertyKey, unknown>>;

export const isObject = (value: unknown): value is Source =>
  typeof value === 'object' && value !== null;

/** A field's place for a sentence of refusal: its names from the top, escaped. */
function whereOf(names: ReadonlyArray<string | number>): string {
  return names.length === 0 ? 'the form' : `field ${lineText(pointerOf(names), NAME_AT)}`;
}

/**
 * An own member of an object, read once: `{ value }` for data, `undefined` when there is none. A getter is refused: it is never run. A Proxy trap that throws is
 * a refusal.
 */
function memberOf(
  source: Source,
  key: string,
  where: string,
): { readonly value: unknown } | undefined {
  let descriptor: PropertyDescriptor | undefined;
  try {
    descriptor = Reflect.getOwnPropertyDescriptor(source, key);
  } catch {
    throw new Refusal(`${where} could not be read.`);
  }

  if (descriptor === undefined) {
    return undefined;
  }

  // The descriptor is the engine's own object: asking it runs no code of the caller's.
  if (!Object.hasOwn(descriptor, 'value')) {
    throw new Refusal(
      `${where} has "${lineText(key, NAME_AT)}" as a getter, which the form does not run.`,
    );
  }

  return { value: descriptor.value as unknown };
}

/** An own data member of an object, or `undefined`. */
function own(source: Source, key: string, where: string): unknown {
  return memberOf(source, key, where)?.value;
}

/** The elements of an array, read as own data, each descriptor once, and counted before any is read. */
function listOf(value: unknown, most: number, where: string, what: string): readonly unknown[] {
  let array: boolean;
  try {
    array = Array.isArray(value);
  } catch {
    // A revoked Proxy.
    throw new Refusal(`${where} could not be read.`);
  }

  if (!array) {
    throw new Refusal(`${where}: ${what} must be a list.`);
  }

  const source = value as Source;
  const length = own(source, 'length', where);
  if (typeof length !== 'number' || !Number.isSafeInteger(length) || length < 0) {
    throw new Refusal(`${where}: ${what} has no length.`);
  }

  if (length > most) {
    throw new Refusal(`${where}: ${what} has more than ${String(most)} entries.`);
  }

  const out: unknown[] = [];
  for (let index = 0; index < length; index += 1) {
    const element = memberOf(source, String(index), where);
    if (element === undefined) {
      throw new Refusal(`${where}: ${what} has a gap at ${String(index)}.`);
    }

    out.push(element.value);
  }

  return out;
}

function flagOf(source: Source, key: string, where: string): boolean {
  const value = own(source, key, where);
  if (value !== undefined && typeof value !== 'boolean') {
    throw new Refusal(`${where}: "${key}" must be true or false.`);
  }

  return value === true;
}

/** A bound of a number: a finite number, or none. */
function boundOf(source: Source, key: string, where: string): number | undefined {
  const value = own(source, key, where);
  if (value !== undefined && (typeof value !== 'number' || !Number.isFinite(value))) {
    throw new Refusal(`${where}: "${key}" must be a finite number.`);
  }

  return value;
}

/** A text member, read up to `most` characters. */
function textOf(source: Source, key: string, where: string, most: number): string | undefined {
  const value = own(source, key, where);
  if (value !== undefined && typeof value !== 'string') {
    throw new Refusal(`${where}: "${key}" must be text.`);
  }

  return value === undefined || value.length <= most ? value : value.slice(0, most);
}

const isScalar = (value: unknown): value is FormScalar =>
  value === null ||
  typeof value === 'string' ||
  typeof value === 'boolean' ||
  (typeof value === 'number' && Number.isFinite(value));

function scalarOf(value: unknown, where: string, what: string): FormScalar {
  if (!isScalar(value)) {
    throw new Refusal(`${where}: ${what} must be text, a finite number, true, false or null.`);
  }

  return value;
}

function clauseOf(value: unknown, where: string, budgets: SchemaFormBudgets): FormClause {
  if (!isObject(value)) {
    throw new Refusal(`${where}: a test of a condition must be an object.`);
  }

  const segments = listOf(
    own(value, 'path', where),
    budgets.segments,
    where,
    'the path of a condition',
  );
  if (segments.length === 0) {
    throw new Refusal(`${where}: the path of a condition is empty.`);
  }

  const path = segments.map((segment) => {
    if (
      typeof segment === 'string' ||
      (typeof segment === 'number' && Number.isSafeInteger(segment) && segment >= 0)
    ) {
      return segment;
    }

    throw new Refusal(
      `${where}: the path of a condition holds a segment that is neither a name nor an index.`,
    );
  });

  const equals = own(value, 'equals', where);
  const present = own(value, 'present', where);
  if ((equals === undefined) === (present === undefined)) {
    throw new Refusal(
      `${where}: a test of a condition must say exactly one of "equals" and "present".`,
    );
  }

  if (present !== undefined) {
    if (typeof present !== 'boolean') {
      throw new Refusal(`${where}: "present" must be true or false.`);
    }

    return { path, present };
  }

  const list = listOf(equals, budgets.equals, where, '"equals"');
  if (list.length === 0) {
    throw new Refusal(`${where}: "equals" is empty, so the test never holds.`);
  }

  return { path, equals: list.map((entry) => scalarOf(entry, where, 'a value of "equals"')) };
}

function conditionsOf(
  value: unknown,
  where: string,
  budgets: SchemaFormBudgets,
): ReadonlyArray<readonly FormClause[]> {
  return listOf(value, budgets.conditions, where, '"conditions"').map((condition) => {
    if (!isObject(condition)) {
      throw new Refusal(`${where}: a condition must be an object.`);
    }

    const clauses = listOf(own(condition, 'when', where), budgets.clauses, where, '"when"');
    if (clauses.length === 0) {
      throw new Refusal(
        `${where}: a condition has no tests, so it always holds. Leave the field unconditional instead.`,
      );
    }

    return clauses.map((clause) => clauseOf(clause, where, budgets));
  });
}

/** Whether a choice's value is of one of the types the field says it has. */
function fits(value: FormScalar, types: readonly string[]): boolean {
  return types.some((type) => {
    switch (type) {
      case 'string':
        return typeof value === 'string';
      case 'integer':
        return typeof value === 'number' && Number.isInteger(value);
      case 'number':
        return typeof value === 'number';
      case 'boolean':
        return typeof value === 'boolean';
      case 'null':
        return value === null;
      default:
        return false;
    }
  });
}

/** The labels of a field's choices: each its own words, or, when two would read alike (`""` and `"(empty)"`), every text written as a JSON string. */
function choiceLabels(choices: readonly FormScalar[]): readonly string[] {
  const plain = choices.map(choiceLabel);
  if (new Set(plain).size === plain.length) {
    return plain;
  }

  return choices.map((choice, at) =>
    typeof choice === 'string' ? lineText(JSON.stringify(choice), LABEL_AT) : (plain[at] ?? ''),
  );
}

function choiceLabel(value: FormScalar): string {
  if (typeof value === 'string') {
    return value === '' ? '(empty)' : lineText(value, LABEL_AT);
  }

  return value === null ? 'null' : String(value);
}

/** A field while it is read: its members are written once, then it is frozen. */
type Draft = {
  -readonly [K in keyof FieldNode]: FieldNode[K];
} & { drawn: boolean; readOnly: boolean };

/** A group or a list not read yet: what its schema holds, and where it is. */
type Queued = {
  readonly draft: Draft;
  readonly raw: unknown;
  readonly extra: unknown;
  readonly path: ReadonlyArray<string | number>;
  readonly depth: number;
};

/** The controls a member by name can be: one value. */
const ONE_VALUE: Partial<Record<FieldControl, true>> = {
  text: true,
  number: true,
  choice: true,
  json: true,
};

const SECRET_LIST = 'It is a list of secrets, which the form does not edit.';

/**
 * Reads the caller's fields into the form's own model, level by level (no recursion), within the budgets. It reads own enumerable data members only (a getter is
 * refused and never runs), refuses an inconsistent shape with a sentence (a name twice, a field both read-only and write-only, a condition with no test, a choice
 * of the wrong type, a list that is not a list), and reads no member it does not know. The model holds no member of the caller's objects. A read-only field is
 * never drawn, so what it holds is not read. A write-only field, and every field under it, is a secret, and its default is not kept.
 */
export function admitModel(
  fields: unknown,
  budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS,
  additional?: unknown,
  withheld = false,
): ModelResult {
  const drafts: Draft[] = [];
  const queue: Queued[] = [];
  let text = 0;
  type Secrets = {
    secret: boolean;
    readonly names: Map<string, Secrets>;
    element: Secrets | undefined;
  };
  const secrets: Secrets = { secret: false, names: new Map(), element: undefined };
  /** Marks a write-only field's place; a number in the path is the element of a list. */
  const markSecret = (path: ReadonlyArray<string | number>): void => {
    let node = secrets;
    for (const segment of path) {
      let next = typeof segment === 'number' ? node.element : node.names.get(segment);
      if (next === undefined) {
        next = { secret: false, names: new Map(), element: undefined };
        if (typeof segment === 'number') {
          node.element = next;
        } else {
          node.names.set(segment, next);
        }
      }

      node = next;
    }

    node.secret = true;
  };

  const spend = (raw: string | undefined, at: number, where: string): void => {
    text += raw === undefined ? 0 : Math.min(raw.length, at);
    if (text > budgets.text) {
      throw new Refusal(
        `${where}: the model holds more than ${String(budgets.text)} characters of text.`,
      );
    }
  };

  /** Reads one field's members, and queues what it holds. `inherited`: a field above it is write-only. */
  const read = (
    value: unknown,
    name: string | undefined,
    path: ReadonlyArray<string | number>,
    depth: number,
    inherited: boolean,
  ): Draft => {
    const where = whereOf(path);
    if (!isObject(value)) {
      throw new Refusal(`${where}: a field must be an object.`);
    }

    if (drafts.length >= budgets.fields) {
      throw new Refusal(`The model has more than ${String(budgets.fields)} fields.`);
    }

    if (depth > budgets.depth) {
      throw new Refusal(`${where} is more than ${String(budgets.depth)} levels deep.`);
    }

    const label = textOf(value, 'label', where, DESCRIPTION_AT);
    const description = textOf(value, 'description', where, DESCRIPTION_AT);
    const format = textOf(value, 'format', where, FORMAT_MAX + 1);
    if (format !== undefined && format.length > FORMAT_MAX) {
      throw new Refusal(`${where}: "format" is longer than ${String(FORMAT_MAX)} characters.`);
    }

    spend(label, LABEL_AT, where);
    spend(description, DESCRIPTION_AT, where);
    spend(name, NAME_MAX, where);

    const typeList = own(value, 'types', where);
    const types =
      typeList === undefined
        ? []
        : listOf(typeList, TYPES.size, where, '"types"').map((type) => {
            if (typeof type !== 'string' || !TYPES.has(type)) {
              throw new Refusal(`${where}: "types" holds a word that is no type.`);
            }

            return type;
          });
    if (new Set(types).size !== types.length) {
      throw new Refusal(`${where}: "types" names a type twice.`);
    }

    const readOnly = flagOf(value, 'readOnly', where);
    const writeOnly = flagOf(value, 'writeOnly', where);
    if (readOnly && writeOnly) {
      throw new Refusal(`${where} is both read-only and write-only.`);
    }

    const secret = writeOnly || inherited;
    if (writeOnly && !inherited) {
      markSecret(path);
    }

    const applicability = own(value, 'applicability', where);
    if (
      applicability !== undefined &&
      applicability !== 'unconditional' &&
      applicability !== 'conditional'
    ) {
      throw new Refusal(`${where}: "applicability" must be "unconditional" or "conditional".`);
    }

    const conditionList = own(value, 'conditions', where);
    const conditions =
      conditionList === undefined ? undefined : conditionsOf(conditionList, where, budgets);
    const conditioned = conditions !== undefined && conditions.length > 0;
    if ((applicability === 'conditional') !== conditioned) {
      throw new Refusal(
        `${where} ${conditioned ? 'names conditions and is not conditional' : 'is conditional and names no condition'}.`,
      );
    }

    const choiceList = own(value, 'enum', where);
    const choices =
      choiceList === undefined
        ? undefined
        : listOf(choiceList, budgets.choices, where, '"enum"').map((choice) =>
            scalarOf(choice, where, 'a choice'),
          );
    if (choices?.length === 0) {
      throw new Refusal(`${where}: "enum" is empty, so the field has no value.`);
    }

    if (
      choices !== undefined &&
      types.length > 0 &&
      choices.some((choice) => !fits(choice, types))
    ) {
      throw new Refusal(`${where}: a choice is not of the field's type.`);
    }

    const draft: Draft = {
      id: drafts.length,
      name,
      label: lineText(label ?? name ?? '', LABEL_AT),
      description:
        description === undefined || description === ''
          ? undefined
          : lineText(description, DESCRIPTION_AT),
      control: 'unsupported',
      reason: undefined,
      integer: false,
      numeral: false,
      minimum: undefined,
      maximum: undefined,
      boolean: false,
      multiline: format === 'textarea' || format === 'multiline',
      oneLine: format === 'line',
      choices: undefined,
      kind: undefined,
      nullable: types.includes('null'),
      required: flagOf(value, 'required', where),
      deprecated: flagOf(value, 'deprecated', where),
      placeholder: undefined,
      conditions: conditioned ? conditions : undefined,
      kids: [],
      item: undefined,
      conditional: [],
      secret,
      weight: 1,
      extra: undefined,
      named: [],
      drawn: false,
      readOnly,
    };
    drafts.push(draft);

    // A read-only field is not drawn, so what it holds is not read.
    if (readOnly) {
      return draft;
    }

    // A secret's default is not kept: not as a placeholder, not at all.
    const fallback = secret ? undefined : own(value, 'default', where);
    if (fallback !== undefined) {
      const defaulted = scalarOf(fallback, where, '"default"');
      draft.placeholder = lineText(defaulted === null ? 'null' : String(defaulted), PLACEHOLDER_AT);
    }

    const children = own(value, 'children', where);
    const items = own(value, 'items', where);
    const extra = own(value, 'additional', where);
    if ((children !== undefined || extra !== undefined) && items !== undefined) {
      throw new Refusal(`${where} has both members and elements.`);
    }

    if (
      (children !== undefined || extra !== undefined) &&
      types.length > 0 &&
      !types.includes('object')
    ) {
      throw new Refusal(`${where} has members and is not an object.`);
    }

    if (items !== undefined && types.length > 0 && !types.includes('array')) {
      throw new Refusal(`${where} has elements and is not a list.`);
    }

    const kinds = types.filter((type) => type !== 'null');
    const only = kinds.length === 1 ? kinds[0] : undefined;
    if (children !== undefined || extra !== undefined || only === 'object') {
      if (children === undefined && extra === undefined) {
        draft.reason = 'The schema does not describe its members.';
      } else {
        draft.control = 'group';
        draft.kind = 'object';
        queue.push({ draft, raw: children, extra, path, depth });
      }
    } else if (items !== undefined || only === 'array') {
      if (items === undefined) {
        draft.reason = 'The schema does not describe its elements.';
      } else if (secret) {
        draft.reason = SECRET_LIST;
      } else {
        draft.control = 'list';
        draft.kind = 'array';
        queue.push({ draft, raw: items, extra: undefined, path, depth });
      }
    } else if (secret) {
      if (only === 'string' && choices === undefined) {
        draft.control = 'secret';
        draft.kind = 'string';
        draft.withheld = withheld;
      } else {
        draft.reason = 'It is a secret that is not text.';
      }
    } else if (choices !== undefined) {
      draft.control = 'choice';
      draft.kind = 'choice';
      const labels = choiceLabels(choices);
      draft.choices = choices.map((choice, at) => {
        spend(typeof choice === 'string' ? choice : '', LABEL_AT, where);
        return { value: choice, label: labels[at] ?? '' };
      });
    } else if (only === 'boolean') {
      draft.control = 'choice';
      draft.kind = 'choice';
      draft.boolean = true;
      draft.choices = [
        { value: true, label: 'true' },
        { value: false, label: 'false' },
      ];
    } else if (only === 'string') {
      draft.control = 'text';
      draft.kind = 'string';
      if (format === 'integer') {
        draft.numeral = true;
        draft.minimum = boundOf(value, 'minimum', where);
        draft.maximum = boundOf(value, 'maximum', where);
      }
    } else if (kinds.length > 0 && kinds.every((type) => type === 'integer' || type === 'number')) {
      draft.control = 'number';
      draft.kind = 'number';
      draft.integer = only === 'integer';
    } else if (kinds.length === 0) {
      // No type: any JSON value.
      draft.control = 'json';
      draft.kind = 'json';
    } else {
      draft.reason = 'The schema says it may be more than one type.';
    }

    return draft;
  };

  /** The value of a member by name of a group: one value, never a secret. */
  const readExtra = (
    raw: unknown,
    path: ReadonlyArray<string | number>,
    depth: number,
    inherited: boolean,
  ): Draft | undefined =>
    raw === undefined ? undefined : read(raw, undefined, [...path, '*'], depth, inherited);

  /** The members of an object: each has a name of its own, unique among its siblings. */
  const readMembers = (
    raw: unknown,
    path: ReadonlyArray<string | number>,
    depth: number,
    inherited: boolean,
  ): Draft[] => {
    const where = whereOf(path);
    const seen = new Set<string>();
    return listOf(raw, budgets.fields, where, 'the fields').map((entry) => {
      if (!isObject(entry)) {
        throw new Refusal(`${where}: a field must be an object.`);
      }

      const name = own(entry, 'name', where);
      if (typeof name !== 'string' || name === '' || name.length > NAME_MAX) {
        throw new Refusal(
          `${where}: a field has no name, or one longer than ${String(NAME_MAX)} characters.`,
        );
      }

      if (seen.has(name)) {
        throw new Refusal(`${where} names "${lineText(name, NAME_AT)}" twice.`);
      }

      seen.add(name);
      return read(entry, name, [...path, name], depth, inherited);
    });
  };

  /** Whether a member by name can be drawn: one value, under no secret. A shape that is no one value is refused. */
  const finishExtra = (
    extra: Draft | undefined,
    secret: boolean,
    where: string,
  ): FieldNode | undefined => {
    if (extra === undefined || !extra.drawn || secret) {
      return undefined;
    }

    if (ONE_VALUE[extra.control] !== true || extra.secret) {
      throw new Refusal(
        `${where}: a member by name must be one value: text, a number, a choice or any JSON value.`,
      );
    }

    return extra;
  };

  try {
    const top = readMembers(fields, [], 0, false);
    const topExtra = readExtra(additional, [], 1, false);
    // Every group and list is read from the queue, level by level.
    for (const { draft, raw, extra, path, depth } of queue) {
      if (draft.control === 'group') {
        draft.kids = raw === undefined ? [] : readMembers(raw, path, depth + 1, draft.secret);
        draft.extra = readExtra(extra, path, depth + 1, draft.secret);
      } else {
        draft.item = read(raw, undefined, [...path, 0], depth + 1, draft.secret);
        // A list of secrets is a secret (see below).
        if (draft.item.secret && !draft.secret) {
          markSecret(path);
        }
      }
    }

    // A field is finished after the fields it holds, which were read after it: the last read first.
    for (let at = drafts.length - 1; at >= 0; at -= 1) {
      const draft = drafts[at];
      if (draft === undefined) {
        continue;
      }

      draft.named = draft.kids.flatMap((kid) => (kid.name === undefined ? [] : [kid.name]));
      draft.kids = draft.kids.filter((kid) => (kid as Draft).drawn);
      draft.extra = finishExtra(
        draft.extra as Draft | undefined,
        draft.secret,
        whereOf([draft.name ?? '']),
      );
      if (draft.item !== undefined && !(draft.item as Draft).drawn) {
        draft.item = undefined;
      }

      // A list whose element is a secret is not edited, and is a secret itself: a new element would start as a secret nobody typed, a removed one would move
      // the caller's secrets, and an error under it may quote one.
      if (draft.item?.secret === true) {
        draft.control = 'unsupported';
        draft.kind = undefined;
        draft.reason = SECRET_LIST;
        draft.item = undefined;
        draft.secret = true;
      }

      // A group with nothing to draw, and a list whose elements cannot be changed, are not drawn.
      const held =
        draft.item === undefined
          ? [...draft.kids, ...(draft.extra === undefined ? [] : [draft.extra])]
          : [draft.item];
      draft.drawn =
        !draft.readOnly &&
        (draft.control === 'group' || draft.control === 'list' ? held.length > 0 : true);
      draft.conditional = [
        ...(draft.conditions === undefined ? [] : [draft]),
        ...held.flatMap((kid) => kid.conditional),
      ];
      // A list draws no element until it has one.
      draft.weight =
        1 + (draft.control === 'group' ? draft.kids.reduce((sum, kid) => sum + kid.weight, 0) : 0);
    }

    for (const draft of drafts) {
      Object.freeze(draft.kids);
      Object.freeze(draft.named);
      Object.freeze(draft.conditional);
      Object.freeze(draft);
    }

    const nodes = top.filter((node) => node.drawn);
    const extra = finishExtra(topExtra, false, 'the form');
    return {
      model: Object.freeze({
        nodes: Object.freeze(nodes),
        conditional: Object.freeze(
          [...nodes, ...(extra === undefined ? [] : [extra])].flatMap((node) => node.conditional),
        ),
        count: drafts.length,
        extra,
        named: Object.freeze(top.flatMap((node) => (node.name === undefined ? [] : [node.name]))),
        secrets,
      }),
    };
  } catch (error) {
    if (error instanceof Refusal) {
      return { refusal: error.message };
    }

    throw error;
  }
}
