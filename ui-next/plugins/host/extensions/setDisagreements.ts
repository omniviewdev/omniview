import { matches } from '../../../../packages/omniviewdev-runtime/src/ui/extensions/typeselect';
import type { ExtensionFactSet } from './extensionContract';

/** A type of a catalog, with the facts it declares: the host sends them, and no reader of the window but this one needs them. */
export type DeclaringType = {
  readonly type: string;
  readonly facts?: ReadonlyArray<{ readonly name: string; readonly kind: string }>;
};

/** The kind a catalog calls what a set calls each of these. A set's kind that is not here is of a later version. */
const DECLARED: Readonly<Record<string, string>> = {
  string: 'string',
  number: 'number',
  list: 'strings',
};

/**
 * Where the sets of a plugin say what the catalog of one of its connections does not: a type that it does not have, or a fact that no type of the set declares with its kind. What disagrees never matches, so that nothing else tells its
 * author. The catalog must be all there is.
 */
export function setDisagreements(
  sets: readonly ExtensionFactSet[],
  provider: string,
  types: readonly DeclaringType[],
): string[] {
  return sets.flatMap(({ protocol, types: named, fields }) => {
    const selectors = named.filter((one) => one.provider === provider);
    if (selectors.length === 0) {
      return [];
    }

    const held = types.filter(({ type }) => selectors.some((one) => matches(one.type, type)));
    const missing = selectors
      .filter((one) => !held.some(({ type }) => matches(one.type, type)))
      .map((one) => `${protocol}: the catalog has no type ${one.type}.`);
    const undeclared =
      held.length === 0
        ? []
        : Object.entries(fields)
            .filter(
              ([name, kind]) =>
                DECLARED[kind] !== undefined &&
                !held.some((type) =>
                  type.facts?.some((fact) => fact.name === name && fact.kind === DECLARED[kind]),
                ),
            )
            .map(
              ([name, kind]) =>
                `${protocol}: no type of the set declares the fact ${name} as a ${kind}.`,
            );
    return [...missing, ...undeclared];
  });
}
