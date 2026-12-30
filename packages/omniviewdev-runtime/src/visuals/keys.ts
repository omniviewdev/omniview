/**
 * The identity of something the host resolves a visual for. The host mints every value from its own identifiers, and nobody parses one:
 *
 *   res:<addressKey>                     a resource (`HostRecord.addressKey`)
 *   res:<addressKey>#<category>/<name>   a part of a resource (`#container/nginx`)
 *   like:<provider>/<type>?<facts>       something that is no resource yet, by what it would be (a chart that nobody installed)
 *   type:<provider>/<type>               a resource type (`type:kubernetes/k8s:apps/deployments`)
 *   conn:<pluginId>/<connectionId>       a connection
 *   folder:<pluginId>/<folderId>         a folder of connections
 *
 * Build one with the functions below; never concatenate one by hand.
 */
export type VisualKey = string;

/** A resource's key, or one of its parts' (`[category, name]`, as the plugin names them: `['container', 'nginx']`). */
export function resourceVisualKey(
  addressKey: string,
  part?: readonly [category: string, name: string],
): VisualKey {
  return part === undefined ? `res:${addressKey}` : `res:${addressKey}#${part[0]}/${part[1]}`;
}

/** What a described thing is said to be: the facts the type's own resources carry, as text or a list of texts. The host takes at most 8, each text of at most 256 bytes and a list of at most 16. */
export type DescribedFacts = Readonly<Record<string, string | readonly string[] | undefined>>;

/**
 * The key of something that is no resource of any view, by what it would be if it were one: the rules of the person and of the packs, and the logo its facts name, apply as they do to a resource of the type with these facts. Reading it (`ResourceGlyph`,
 * `useVisual`) asks the host for it, at most 1,024 at once. With no facts it means some object of the type, and the type's default answers, that of a group of types included; with facts, only a rule, a logo or an owner does, and the glyph that stands in is drawn for the rest. The same facts give the same key, whatever their order; a fact that is `undefined` or empty is not said. A host that predates it resolves nothing, and the glyph that stands in is drawn.
 */
export function describedVisualKey(
  provider: string,
  type: string,
  facts: DescribedFacts,
): VisualKey {
  const said = Object.entries(facts)
    .filter(([, value]) => value !== undefined && value.length > 0)
    .sort(([a], [b]) => (a < b ? -1 : 1));
  return `like:${provider}/${type}?${JSON.stringify(Object.fromEntries(said))}`;
}

/** The key of a resource type: the default every resource of the type falls back to. */
export function typeVisualKey(provider: string, type: string): VisualKey {
  return `type:${provider}/${type}`;
}

/**
 * A connection's key.
 * @deprecated Use `connectionIdentity`, whose answer goes to the `identity` of the kit's parts: they draw the connection's own letters, colour and picture.
 */
export function connectionVisualKey(pluginId: string, connectionId: string): VisualKey {
  return `conn:${pluginId}/${connectionId}`;
}

export function folderVisualKey(pluginId: string, folderId: string): VisualKey {
  return `folder:${pluginId}/${folderId}`;
}
