import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';

// The providers package stands alone (it depends on the Wails runtime only), so it calls the host's opener by name: `Call.ByName('main.AppService.OpenExternalURL', address)`. Wails turns the name into
// the id of the generated binding (FNV-32a of the name); a method renamed in Go moves the id, and a name nothing binds answers `unknown bound method name`. This pins the name to the binding.

const ROOT = join(import.meta.dirname, '..', '..');
const BINDING = readFileSync(join(ROOT, 'packages', 'omniviewdev-runtime', 'src', 'bindings', 'github.com', 'omniviewdev', 'omniview', 'appservice.ts'), 'utf8');
const PROVIDERS_HOOKS = readFileSync(join(ROOT, 'packages', 'omniviewdev-providers', 'lib', 'portforward', 'hooks.tsx'), 'utf8');

/** FNV-32a of the bound method's fully qualified name: the id Wails gives it. */
export function wailsMethodId(name: string): number {
  let hash = 0x811c9dc5;
  for (const byte of new TextEncoder().encode(name)) {
    hash = Math.imul(hash ^ byte, 0x01000193) >>> 0;
  }

  return hash;
}

/** The names a source calls through `Call.ByName(...)`. */
export function boundNamesCalled(source: string): string[] {
  return [...source.matchAll(/Call\s*\.\s*ByName\(\s*['"]([^'"]+)['"]/g)].map((found) => found[1]);
}

/** The method each id of a generated binding file belongs to: `OpenExternalURL` -> 1691046826. */
export function idsOfBinding(binding: string): Map<string, number> {
  return new Map([...binding.matchAll(/export function (\w+)\([^)]*\)[^{]*\{\s*return \$Call\.ByID\((\d+)/g)].map((found) => [found[1], Number(found[2])]));
}

/** Why a name does not match the binding (an empty list: it does). */
export function nameProblems(name: string, binding: string): string[] {
  const method = name.split('.').at(-1) ?? '';
  const id = idsOfBinding(binding).get(method);
  if (id === undefined) {
    return [`${name}: the binding has no method ${method}`];
  }

  return id === wailsMethodId(name) ? [] : [`${name}: hashes to ${wailsMethodId(name)}, the binding carries ${id}`];
}

const CREDENTIALS_BINDING = readFileSync(join(ROOT, 'packages', 'omniviewdev-runtime', 'src', 'bindings', 'github.com', 'omniviewdev', 'omniview', 'backend', 'pkg', 'plugin', 'credentialservice.ts'), 'utf8');
const CREDENTIALS_SERVICE = readFileSync(join(import.meta.dirname, 'credentials-page', 'service.ts'), 'utf8');

describe('the Credentials page\'s call by name matches the generated binding', () => {
  it('names the method that suggests, and only it, with the id the binding carries', () => {
    const names = boundNamesCalled(CREDENTIALS_SERVICE);
    expect(names).toEqual(['github.com/omniviewdev/omniview/backend/pkg/plugin.CredentialService.SuggestCredentials']);
    expect(names.flatMap((name) => nameProblems(name, CREDENTIALS_BINDING))).toEqual([]);
  });
});

describe('the providers\' call of the host\'s opener by name matches the generated binding', () => {
  it('hashes a name as Wails does, and fails a renamed name or a stale id (the control of the check)', () => {
    expect(wailsMethodId('main.AppService.OpenExternalURL')).toBe(1691046826);
    expect(nameProblems('main.AppService.OpenExternalURL', BINDING)).toEqual([]);
    expect(nameProblems('main.AppService.OpenExternalUrl', BINDING)).toHaveLength(1);
    expect(nameProblems('main.AppService.OpenURL', BINDING)).toHaveLength(1);
    expect(nameProblems('main.AppService.OpenExternalURL', BINDING.replace('ByID(1691046826', 'ByID(1691046827'))).toHaveLength(1);
    expect(boundNamesCalled('await Call.ByName(\'main.AppService.Renamed\', a)')).toEqual(['main.AppService.Renamed']);
  });

  it('names the host\'s opener, and only it, with the id the binding carries', () => {
    const names = boundNamesCalled(PROVIDERS_HOOKS);
    expect(names).toEqual(['main.AppService.OpenExternalURL']);
    expect(names.flatMap((name) => nameProblems(name, BINDING))).toEqual([]);
  });
});
