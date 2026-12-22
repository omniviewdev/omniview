import fs from 'node:fs';
import path from 'node:path';
import * as runtime from '@omniviewdev/runtime';
import * as runtimeApi from '@omniviewdev/runtime/api';
import * as runtimeModels from '@omniviewdev/runtime/models';
import * as runtimeUiV2 from '@omniviewdev/runtime/ui/v2';
import * as wailsRuntime from '@omniviewdev/runtime/runtime';
import { describe, expect, it } from 'vitest';
import { safeFilename } from '../../../../packages/omniviewdev-vite-plugin/src/safeFilename';
import { SHARED_PACKAGES } from '../../../../packages/omniviewdev-vite-plugin/src/sharedPackages';

/**
 * Plugin JavaScript runs in the host's realm and receives the modules in
 * `shared_dependencies.ts` unchanged: through the SystemJS import map in
 * production and through `window.__OMNIVIEW_SHARED__` in development. A
 * binding exported from them is a binding every plugin can call.
 *
 * The MCP settings binding is host-only: its client-setup call puts the
 * bearer credential on the clipboard. Pending approvals and their answers
 * must not appear in shared modules either; they stay in native consent.
 *
 * Background inventory attachment and unrestricted action orchestration are
 * also private host calls. Legacy clients retain only their resource actions.
 */
const HOST_ONLY_NAMES = [
  'boundTo',
  'McpRelayClient',
  'ResolveConfirmation',
  'ListPendingConfirmations',
  'PendingConfirmation',
  'ConfirmationResolved',
  'CopyClientSetup',
  'EstateInventoryBinding',
  'AttachEstateInventory',
  'GetHostActions',
  'ListPinned',
  'actionDescriptorDigestOf',
  'applyResource',
  'assertHostActionRequestBudget',
  'callHostAction',
  'confirmExtensionCommand',
  'previewAction',
  'retryAction',
  'runBulkAction',
  'runDeleteBatch',
  'watchHostActionReadiness',
  'withdrawDeleteBatch',
  'withHostActionConnectionReady',
] as const;

// The shared list itself cannot be imported here (its monaco entries do not
// resolve under vitest). Read the list as text and import its runtime entries
// through the same aliases as the host, before the per-test timer starts.
const runtimeModules: Record<string, Record<string, unknown>> = {
  '@omniviewdev/runtime': runtime,
  '@omniviewdev/runtime/api': runtimeApi,
  '@omniviewdev/runtime/runtime': wailsRuntime,
  '@omniviewdev/runtime/models': runtimeModels,
};

const sharedList = fs.readFileSync(path.resolve(__dirname, 'shared_dependencies.ts'), 'utf8');
const sharedRuntimeEntries = [...sharedList.matchAll(/^\s*'(@omniviewdev\/runtime(?:\/[^']+)?)':(.*)$/gm)];

const shimsDirectory = path.resolve(__dirname, '../../../../packages/omniviewdev-vite-plugin/shims');
const shimExports = (specifier: string): string[] => {
  const shim = fs.readFileSync(path.join(shimsDirectory, `${safeFilename(specifier)}.mjs`), 'utf8');
  return [...shim.matchAll(/^export \{ binding\d+ as "([^"]+)" \};$/gm)].map(match => match[1]);
};

/** Every name reachable from a module by its exports, and by the members of exported namespaces. */
const reachableNames = (module: Record<string, unknown>): string[] => {
  const names: string[] = [];
  for (const [name, value] of Object.entries(module)) {
    names.push(name);
    if ((typeof value === 'object' && value !== null) || typeof value === 'function') {
      names.push(...Object.keys(value));
    }
  }

  return names;
};

describe('plugin-shared surface', () => {
  it('covers every runtime module shared with plugins in production and development', () => {
    const sharedRuntimeSpecifiers = sharedRuntimeEntries.map(([, specifier]) => specifier);
    expect(sharedRuntimeSpecifiers).toEqual(Object.keys(runtimeModules));
    for (const [, specifier, loader] of sharedRuntimeEntries) {
      expect(loader.trim()).toBe(`async () => import('${specifier}'),`);
    }

    expect(SHARED_PACKAGES.filter(name => name === '@omniviewdev/runtime' || name.startsWith('@omniviewdev/runtime/')))
      .toEqual(sharedRuntimeSpecifiers);
  });

  it.each(Object.keys(runtimeModules))('%s does not expose private host services', (specifier) => {
    const names = [...reachableNames(runtimeModules[specifier]), ...shimExports(specifier)];

    expect(HOST_ONLY_NAMES.filter(name => names.includes(name))).toEqual([]);
  });

  // The new shell shares one runtime entry with plugins, apart from the list above: the host's apply client among these must never be on it.
  it('the next shell\'s plugin entry, ui/v2, does not expose private host services, the apply client among them', () => {
    const names = reachableNames(runtimeUiV2);

    expect(names).toContain('runAction');
    expect(HOST_ONLY_NAMES.filter(name => names.includes(name))).toEqual([]);
  });

  it('does not add raw action calls to the shared runtime root', () => {
    const root = [...Object.keys(runtime), ...shimExports('@omniviewdev/runtime')];
    expect(root.filter(name => [
      'AttachStreamAction', 'CancelStreamAction', 'GetActions', 'ListenStreamAction', 'StreamAction', 'startResourceAction',
    ].includes(name))).toEqual([]);
  });

  it('the generated @omniviewdev/runtime/api shim exports exactly the module\'s names', () => {
    const shimNames = shimExports('@omniviewdev/runtime/api').sort();
    const moduleNames = Object.keys(runtimeModules['@omniviewdev/runtime/api']).sort();

    expect(shimNames, 'regenerate shims: pnpm --filter @omniviewdev/vite-plugin generate-shims').toEqual(moduleNames);
  });
});
