import type { IdentityRef } from '@omniviewdev/kit';
import { connectionVisualKey } from './keys';

/** A connection as the window and the pages name one: the plugin that has it, the plugin's key for it, and the name a person knows it by. */
export type NamedConnection = {
  readonly plugin: string;
  readonly key: string;
  readonly name: string;
};

/**
 * What stands for a connection wherever it is named: hand it to the kit's parts that take an `identity` (a row, a tree node, a crumb, a fact, the subject of a question) or to `Avatar`. This is the only maker of one, so every surface asks the
 * window's visual store for the same look: the letters and the colour the host gave the connection, or what a person chose.
 */
export const connectionIdentity = ({ plugin, key, name }: NamedConnection): IdentityRef => ({
  visual: connectionVisualKey(plugin, key),
  name,
});
