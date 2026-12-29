// The authority under which the host last admitted a read of a route's type, as this window heard it from the views it opened. The host can bind a source again under another authority with no change of the
// connection (a `sourceReset` that carries the new target): a target resolved before then names the old one, and what is read now is of the other. Nothing else tells the window.

import { addListener } from '../../listen';

const admitted = new Map<string, string>();
const listeners = new Set<() => void>();
const keyOf = (plugin: string, route: string, provider: string, type: string) =>
  JSON.stringify([plugin, route, provider, type]);

export function noteAdmittedAuthority(
  plugin: string,
  route: string,
  provider: string,
  type: string,
  authority: string,
): void {
  const key = keyOf(plugin, route, provider, type);
  if (admitted.get(key) === authority) return;
  admitted.set(key, authority);
  for (const listener of listeners) listener();
}

export function admittedAuthority(
  plugin: string,
  route: string,
  provider: string,
  type: string,
): string | undefined {
  return admitted.get(keyOf(plugin, route, provider, type));
}

export function subscribeAdmittedAuthority(listener: () => void): () => void {
  return addListener(listeners, listener);
}
