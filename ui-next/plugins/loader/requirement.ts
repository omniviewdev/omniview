// What a plugin's manifest asks of another plugin's connections (`requires.connections`), in either of its forms: `operations` and `resource_types`, which are one grant, or `grants`. An operation of one grant is never said of a type of
// another. Go sends a missing list as null.

export type RequiredGrant = {
  readonly operations?: readonly string[] | null | undefined;
  readonly resource_types?: readonly string[] | null | undefined;
};
export type RequiredConnection = RequiredGrant & {
  readonly plugin: string;
  readonly grants?: readonly RequiredGrant[] | null | undefined;
  readonly optional?: boolean | undefined;
};

export const grantsOf = (connection: RequiredConnection): readonly RequiredGrant[] =>
  connection.grants ?? [connection];
