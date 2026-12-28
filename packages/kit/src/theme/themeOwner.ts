/** An unescaped plugin ID, or an explicit personal theme owner. */
export type ThemeOwner = string | { readonly kind: 'user' };

const idPattern =
  /^(?:plugin:((?:[A-Za-z0-9._~-]|%[0-9A-F]{2})+)\/|(user:))[a-z][a-z0-9-]{0,63}\/[a-z][a-z0-9-]{0,63}$/;

/** Encode a plugin ID exactly as the host does for its owner-qualified theme IDs. */
function encodeOwner(owner: string): string | undefined {
  if (!owner) {
    return undefined;
  }

  // Go query escaping, except spaces are %20 rather than '+'.
  try {
    return encodeURIComponent(owner).replace(
      /[!'()*]/g,
      (char) => `%${char.charCodeAt(0).toString(16).toUpperCase()}`,
    );
  } catch (error) {
    if (!(error instanceof URIError)) {
      throw error;
    }

    return undefined;
  }
}

export function themeOwnerPrefix(owner: ThemeOwner): string | undefined {
  if (typeof owner !== 'string') {
    return owner?.kind === 'user' ? 'user:' : undefined;
  }

  const segment = encodeOwner(owner);
  return segment === undefined ? undefined : `plugin:${segment}/`;
}

/** The canonical encoded plugin owner segment, or the reserved `user:` owner. */
export function themeVariantOwner(id: string): string | undefined {
  if (id.length > 256 || id !== id.trim()) {
    return undefined;
  }

  const match = idPattern.exec(id);
  const plugin = match?.[1];
  if (!plugin?.includes('%')) {
    return plugin ?? match?.[2];
  }

  try {
    return encodeOwner(decodeURIComponent(plugin)) === plugin ? plugin : undefined;
  } catch (error) {
    if (!(error instanceof URIError)) {
      throw error;
    }

    return undefined;
  }
}
