/**
 * The identity of something the host resolves a visual for. The host mints every value from its own identifiers, and nobody parses one:
 *
 *   res:<addressKey>                     a resource (`HostRecord.addressKey`)
 *   res:<addressKey>#<category>/<name>   a part of a resource (`#container/nginx`)
 *   type:<provider>/<type>               a resource type (`type:kubernetes/k8s:apps/deployments`)
 *   conn:<pluginId>/<connectionId>       a connection
 *   folder:<pluginId>/<folderId>         a folder of connections
 *
 * Build one with the functions below; never concatenate one by hand.
 */
export type VisualKey = string;

/** A resource's key, or one of its parts' (`[category, name]`, as the plugin names them: `['container', 'nginx']`). */
export function resourceVisualKey(addressKey: string, part?: readonly [category: string, name: string]): VisualKey {
  return part === undefined ? `res:${addressKey}` : `res:${addressKey}#${part[0]}/${part[1]}`;
}

/** The key of a resource type: the default every resource of the type falls back to. */
export function typeVisualKey(provider: string, type: string): VisualKey {
  return `type:${provider}/${type}`;
}

export function connectionVisualKey(pluginId: string, connectionId: string): VisualKey {
  return `conn:${pluginId}/${connectionId}`;
}

export function folderVisualKey(pluginId: string, folderId: string): VisualKey {
  return `folder:${pluginId}/${folderId}`;
}
