import { test } from 'vitest';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { dirname, join, resolve as resolvePath } from 'node:path';
import { fileURLToPath } from 'node:url';
import { isBindingModule, tracedWailsCall, WAILS_RUNTIME } from '../tracedWailsCall';

const repo = resolvePath(dirname(fileURLToPath(import.meta.url)), '../../..')
  .split('\\')
  .join('/');
const bindingsRoot = `${repo}/packages/omniviewdev-runtime/src/bindings`;
const wailsCall = `${repo}/ui-next/telemetry/wailsCall.ts`;

type Resolve = (source: string, importer: string | undefined) => string | null;
const plugin = tracedWailsCall({ bindingsRoot, wailsCall });
const resolve = plugin.resolveId as unknown as Resolve;

function generated(dir: string, files: string[] = []): string[] {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) {
      generated(p, files);
    } else if (name.endsWith('.ts') && !name.endsWith('.d.ts')) {
      files.push(p);
    }
  }

  return files;
}

test('runs before the other resolvers', () => {
  assert.equal(plugin.enforce, 'pre');
});

test('every generated binding module that imports the runtime gets the traced Call', () => {
  const modules = generated(bindingsRoot).filter((file) =>
    readFileSync(file, 'utf8').includes(`from "${WAILS_RUNTIME}"`),
  );
  const callers = modules.filter((file) => readFileSync(file, 'utf8').includes('$Call.ByID('));
  assert.ok(callers.length > 30, `found ${String(callers.length)} binding modules`);
  for (const file of modules) {
    assert.equal(resolve(WAILS_RUNTIME, file), wailsCall, file);
  }
});

test('nothing else is redirected: the runtime package, ui-next, wailsCall.ts itself, other specifiers, virtual ids', () => {
  const others = [
    `${repo}/packages/omniviewdev-runtime/src/runtime.ts`,
    `${repo}/packages/omniviewdev-runtime/src/resource/v2/client.ts`,
    `${repo}/packages/omniviewdev-runtime/src/bindings-extra/x.ts`,
    `${repo}/ui-next/perf/host.ts`,
    wailsCall,
    `${repo}/node_modules/@wailsio/runtime/dist/index.js`,
    '\0virtual:bindings/x',
    undefined,
  ];
  for (const importer of others) {
    assert.equal(resolve(WAILS_RUNTIME, importer), null, String(importer));
  }

  const binding = `${bindingsRoot}/github.com/omniviewdev/omniview/internal/telemetry/telemetrybinding.ts`;
  for (const source of ['@wailsio/runtime/cancellable', './models.js', 'react']) {
    assert.equal(resolve(source, binding), null, source);
  }
});

test('importer ids are normalised: Windows separators, a query, a trailing slash on the root', () => {
  assert.ok(
    isBindingModule(
      'C:\\repo\\packages\\omniviewdev-runtime\\src\\bindings\\a\\b.ts',
      'C:/repo/packages/omniviewdev-runtime/src/bindings',
    ),
  );
  assert.ok(
    isBindingModule(
      'C:/repo/packages/omniviewdev-runtime/src/bindings/a/b.ts?v=123',
      'C:\\repo\\packages\\omniviewdev-runtime\\src\\bindings\\',
    ),
  );
  assert.ok(
    !isBindingModule(
      'C:/repo/packages/omniviewdev-runtime/src/bindingsX/b.ts',
      'C:/repo/packages/omniviewdev-runtime/src/bindings',
    ),
  );
  const winPlugin = tracedWailsCall({
    bindingsRoot: 'C:\\repo\\bindings',
    wailsCall: 'C:\\repo\\ui-next\\telemetry\\wailsCall.ts',
  });
  assert.equal(
    (winPlugin.resolveId as unknown as Resolve)(WAILS_RUNTIME, 'C:/repo/bindings/x.ts'),
    'C:/repo/ui-next/telemetry/wailsCall.ts',
  );
});
