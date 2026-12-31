import type { NamedResource } from './scene';
import type { ReadNode, ReadResource } from './read';

// What a person calls a resource. An id is often no name (a cloud provider's record, an address), so a plugin can declare the fact `displayName` of a type, a string, and every place that names a resource of the graph says it in place of the id. The id is then said
// second, for two resources can have one name. The text is the plugin's: it is made one line of plain text, and is at most `NAME_LIMIT` characters.

/** The declared fact that holds what a person calls the resource. */
export const NAME_FACT = 'displayName';

const NAME_LIMIT = 128;
const ESCAPES = /\u001b\[[0-?]*[ -/]*[@-~]|\u001b\][^\u0007\u001b]*(?:\u0007|\u001b\\)/g;

/** The name that the recorded facts of a resource give it, or none: a fact that is no text, or that holds nothing to read. */
export function recordedName(facts: ReadNode['attributes']): string | undefined {
  return plainName(
    facts !== undefined && Object.hasOwn(facts, NAME_FACT) ? facts[NAME_FACT] : undefined,
  );
}

/** A recorded value as one line of plain text that can stand as a name, or nothing. */
export function plainName(value: unknown): string | undefined {
  if (typeof value !== 'string') {
    return undefined;
  }

  // Direction overrides and characters that draw nothing go: with them a name can be read as another.
  const text = value
    .replace(ESCAPES, '')
    .replace(/\p{Cc}/gu, ' ')
    .replace(/[\p{Cf}\p{Co}\p{Default_Ignorable_Code_Point}\u2800]/gu, '')
    .replace(/\s+/g, ' ')
    .trim();
  const letters = [...text];
  // The middle gives way, since both ends tell a name apart.
  return text === ''
    ? undefined
    : letters.length <= NAME_LIMIT
      ? text
      : `${letters.slice(0, NAME_LIMIT / 2).join('')}…${letters.slice(1 - NAME_LIMIT / 2).join('')}`;
}

/** What a resource is called, and its id where that is another text. */
export function calledOf({
  resource,
  attributes,
}: {
  readonly resource: NamedResource<ReadResource>;
  readonly attributes?: ReadNode['attributes'];
}): { readonly name: string; readonly id: string | undefined } {
  const { id } = resource.reference.address;
  const name = recordedName(attributes);
  return name === undefined || name === id ? { name: id, id: undefined } : { name, id };
}
