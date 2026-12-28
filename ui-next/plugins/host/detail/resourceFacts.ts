import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import type { ShownReading } from '../../../../packages/omniviewdev-runtime/src/resource/v2/shown';

/** A resource the window asks the host about (`ExtensionAuthority.want`), as one key. */
export const needOf = (plugin: string, connection: string, key: string): string =>
  JSON.stringify([plugin, connection, key]);

/** The facts of a point of the host at a resource: the catalogue's (`facts` of `resource-tab`, `resource-item` and `resource-section`), each absent where the host has none of it, and those of its type that offers name, none of which has a name of the catalogue's. */
export function resourceFacts(
  plugin: string,
  connection: string,
  key: string,
  { reference, name, scope, version, facts }: ShownReading,
) {
  const { provider, type, id } = reference.address;
  return Object.freeze({
    ...facts,
    plugin,
    connection,
    resourceType: typeVisualKey(provider, type),
    resourceKey: key,
    provider,
    type,
    id,
    ...(name ? { name } : {}),
    ...(scope ? { scope: Object.freeze([...scope]) } : {}),
    ...(version ? { version } : {}),
  });
}
