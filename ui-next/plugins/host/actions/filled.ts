import { parseAppError, type ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import type { ChosenObject } from '../../../../packages/omniviewdev-runtime/src/action/hostTypes';
import { matches } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/typeselect';
import type { ExtensionSource } from '../extensionContract';
import type { LinkedObject } from '../extensionMenu';
import { grantsOf } from '../requirement';
import type { LentConnection } from './project/extension';
import type { ActionItemV1 } from './types';

// What a menu item that fills a parameter needs. It is a module of its own, loaded with the first source that has such an item, so that the window's entry does not carry it.

/** What a run takes: the object the host fills from, the descriptor as the form draws it (without the parameters that the host fills), and what the window says of a refusal. */
export type Filling = { readonly chosen: ChosenObject; readonly drawn: ActionDescriptor; readonly refusal: (error: unknown) => string | undefined };

/** The host's refusal of an object that changed, which it also words so (`holdsChosen`). */
const objectChanged = 'The object you chose is gone, or another one is in its place. Choose it again.';

/** `filledFrom` once it holds what the contributor requires. */
export type FilledBy = (item: ActionItemV1, fill: ChosenObject['fill'], lent: LentConnection | undefined, object: LinkedObject | undefined) => ReturnType<typeof filledFrom>;

// Recognised by the host's sentence and its word that no plugin was called, and said from the window's own copy: nothing an error carries is shown.
function refusal(error: unknown): string | undefined {
  const { code, detail, notDispatched } = parseAppError(error);
  return code === 'CONFLICT' && notDispatched === true && detail === objectChanged ? objectChanged : undefined;
}

/**
 * The filling of an action's parameters from the object a menu is on, where that object is of the lent connection, has each fact, is of a type that the contributor requires (`requires`), and the action takes
 * each named parameter as text. A type it does not require is not lent to it, and an action that does more than read takes `update` of that type: the host would refuse the run.
 */
export function filledFrom(
  { requires }: Pick<ExtensionSource, 'requires'>, item: ActionItemV1, fill: ChosenObject['fill'], lent: LentConnection | undefined, object: LinkedObject | undefined,
): { readonly item: ActionItemV1; readonly filling: Filling } | undefined {
  const reference = lent && object?.plugin === lent.owner && object.connection === lent.connection ? object.reference() : undefined;
  const { descriptor } = item;
  const schema = descriptor.paramsSchema;
  const connection = requires?.connections?.find(({ plugin }) => plugin === lent?.owner);
  const asks = (operation: string, type: string) => connection !== undefined && grantsOf(connection).some(({ operations, resource_types }) => operations?.includes(operation) === true && resource_types?.some(pattern => matches(pattern, type)) === true);
  if (!reference || !schema || !asks('catalog', reference.address.type) || (descriptor.effect !== 'read' && !asks('update', reference.address.type))) {
    return undefined;
  }

  const { address: { provider, authority, type, scope, id }, incarnation } = reference;
  const has = (fact: string) => fact === 'key' || (fact === 'id' ? id : fact === 'incarnation' ? incarnation : scope.find(({ dimension }) => `scope.${dimension}` === fact)?.value);
  const properties = schema.properties ?? {};
  if (!Object.entries(fill).every(([name, fact]) => Object.hasOwn(properties, name) && properties[name]?.type === 'string' && has(fact))) {
    return undefined;
  }

  // The host reads a reference strictly, and a page's may hold more: only its own members are sent.
  const address = { provider, authority, type, scope: scope.map(({ dimension, value }) => ({ dimension, value })), id };
  const given = (name: string) => !Object.hasOwn(fill, name);
  const drawn = { ...descriptor, paramsSchema: { ...schema, properties: Object.fromEntries(Object.entries(properties).filter(([name]) => given(name))), required: schema.required?.filter(given) ?? [] } };
  return { item, filling: { refusal, drawn, chosen: { reference: incarnation === undefined ? { address } : { address, incarnation }, fill } } };
}
