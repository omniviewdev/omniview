import type {
  SchemaFormField,
  SchemaFormItem,
  SchemaFormObject,
  SchemaFormValue,
} from '@omniviewdev/kit';
import { pointerOf } from '../../../shell/core/actions/pointer';
import { pluginSays } from './availability';
import { EXPECTED_SOURCE_REVISION } from '../../../shell/core/actions/parameters';

// A plugin's field map, read against the form that is drawn. The keys and the sentences are the plugin's: a key is only ever looked up, never shown, and a sentence
// is shown quoted under the plugin's name, at the field it names. A write-only field shows the kit's fixed sentence in its place (`SchemaForm`'s own rule).

/** A run that answered the window and refused its input by field: what was typed, and the plugin's map. */
export type Refused = {
  readonly draft: SchemaFormObject;
  readonly fields: Readonly<Record<string, string>>;
};

/** What a field map comes to in an action's form. */
export type FieldRefusal = {
  /** The sentence of each drawn field the map names, by JSON Pointer. */
  readonly errors: Readonly<Record<string, string>>;
  /** The sentence for the bound source revision, which the dialog draws beside the form. */
  readonly revision: string | undefined;
  /** How many places the map names that the dialog does not draw. */
  readonly unplaced: number;
};

/** The form as it is drawn: the field model, and the draft that decides which list elements and members by name it has. */
export type DrawnForm = {
  readonly fields: readonly SchemaFormField[];
  readonly additional: SchemaFormItem | undefined;
  readonly draft: SchemaFormObject;
};

const INDEX = /^(?:0|[1-9][0-9]*)$/;

/** The kit draws a field that is not read-only, and an object or a list only when it draws something in it. */
function drawn(item: SchemaFormItem): boolean {
  if (item.readOnly === true) {
    return false;
  }

  if (item.types?.includes('object') === true) {
    return (
      (item.children?.some(drawn) ?? false) ||
      (item.additional !== undefined && drawn(item.additional))
    );
  }

  return item.types?.includes('array') !== true || (item.items !== undefined && drawn(item.items));
}

function drawnAt({ fields, additional, draft }: DrawnForm, pointer: string): boolean {
  let item: SchemaFormItem | undefined;
  let value: SchemaFormValue | undefined = draft;
  for (const escaped of pointer.slice(1).split('/')) {
    const segment = escaped.replaceAll('~1', '/').replaceAll('~0', '~');
    if (item?.types?.includes('array') === true) {
      if (!Array.isArray(value) || !INDEX.test(segment) || Number(segment) >= value.length) {
        return false;
      }

      item = item.items;
      value = (value as readonly SchemaFormValue[])[Number(segment)];
    } else {
      if (item !== undefined && item.types?.includes('object') !== true) {
        return false;
      }

      const members: readonly SchemaFormField[] =
        item === undefined ? fields : (item.children ?? []);
      const extra: SchemaFormItem | undefined = item === undefined ? additional : item.additional;
      const held: SchemaFormValue | undefined =
        value !== null &&
        typeof value === 'object' &&
        !Array.isArray(value) &&
        Object.hasOwn(value, segment)
          ? (value as SchemaFormObject)[segment]
          : undefined;
      item =
        members.find(({ name }) => name === segment) ?? (held === undefined ? undefined : extra);
      value = held;
    }

    if (item === undefined || !drawn(item)) {
      return false;
    }
  }

  return true;
}

/** Puts each sentence of `map` at the field it names, or counts it. `revision` says the dialog draws the bound source revision. */
export function placeRefusal(
  map: Refused['fields'],
  form: DrawnForm,
  revision: boolean,
  plugin: string,
): FieldRefusal {
  const bound = pointerOf([EXPECTED_SOURCE_REVISION]);
  const errors: Record<string, string> = {};
  let revisionSentence: string | undefined;
  let unplaced = 0;
  for (const [pointer, sentence] of Object.entries(map)) {
    if (revision && pointer === bound) {
      revisionSentence = pluginSays(plugin, sentence);
    } else if (drawnAt(form, pointer)) {
      errors[pointer] = pluginSays(plugin, sentence);
    } else {
      unplaced += 1;
    }
  }

  return { errors, revision: revisionSentence, unplaced };
}

/** The host's words over a form a plugin refused: never a key or a sentence of the plugin's. */
export function refusalText({ errors, revision, unplaced }: FieldRefusal): string {
  const marked = revision !== undefined || Object.keys(errors).length > 0;
  const lead = marked
    ? 'The request was not accepted. Check the marked parameters.'
    : 'The request was not accepted.';
  if (unplaced === 0) {
    return lead;
  }

  const problems =
    unplaced === 1 ? 'problem from the plugin matches' : 'problems from the plugin match';
  return `${lead} ${unplaced} ${marked ? 'further ' : ''}${problems} no field here.`;
}
