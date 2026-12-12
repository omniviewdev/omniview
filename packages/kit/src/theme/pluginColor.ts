import { TOKEN_PREFIX } from '../../tokens/manifest.ts';

const segment = /^[a-z][a-z0-9-]{0,63}$/;
const hex = /^#[a-fA-F0-9]{6}(?:[a-fA-F0-9]{2})?$/;

export function isThemeColor(value: unknown): value is string {
  return typeof value === 'string' && hex.test(value) && value === value.trim();
}

/** Use the active CSS scope's scheme; a missing default uses that scope's parent role. */
export function pluginColorDefault(
  defaults: { readonly light?: string | undefined; readonly dark?: string | undefined } | null | undefined,
  parent: string,
): string | undefined {
  const light = isThemeColor(defaults?.light) ? defaults.light : undefined;
  const dark = isThemeColor(defaults?.dark) ? defaults.dark : undefined;
  return light === dark ? light : `light-dark(${light ?? parent}, ${dark ?? parent})`;
}

/** The separator cannot appear in either segment, so independent owners never collide. */
export function pluginColorProperty(owner: string, id: string): string | undefined {
  if (!segment.test(owner) || !segment.test(id) || owner !== owner.trim() || id !== id.trim()) {
    return undefined;
  }

  return `${TOKEN_PREFIX}plugin-${owner}_${id}`;
}
