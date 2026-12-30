// The Vite choke point for binding tracing (vite.config.ts, ui-next builds only): a generated Wails binding module's import of
// `@wailsio/runtime` resolves to ui-next/telemetry/wailsCall.ts, whose `Call.ByID` is traced. Nothing else is redirected:
// not the runtime package's own modules, not ui-next code, not wailsCall.ts's own import of the runtime.
//
// Vite hands this hook importer ids with forward slashes on every platform, and sometimes with a `?query`; both are
// normalised before the comparison, and the bindings root is compared as a directory prefix.

import type { Plugin } from 'vite';

export const WAILS_RUNTIME = '@wailsio/runtime';

function normalise(id: string): string {
  const bare = id.split('?')[0].split('#')[0];
  return bare.replace(/\\/g, '/');
}

/** True for a module the Wails generator wrote: anything under the bindings root, models included. */
export function isBindingModule(importer: string | undefined, bindingsRoot: string): boolean {
  if (!importer || importer.startsWith('\0')) {
    return false;
  }

  const root = normalise(bindingsRoot).replace(/\/+$/, '') + '/';
  return normalise(importer).startsWith(root);
}

export type TracedWailsCallOptions = {
  /** Absolute path of the generated bindings (packages/omniviewdev-runtime/src/bindings). */
  readonly bindingsRoot: string;
  /** Absolute path of ui-next/telemetry/wailsCall.ts. */
  readonly wailsCall: string;
};

export function tracedWailsCall(opts: TracedWailsCallOptions): Plugin {
  const target = normalise(opts.wailsCall);
  return {
    name: 'omniview-traced-wails-call',
    enforce: 'pre',
    resolveId(source, importer) {
      if (source !== WAILS_RUNTIME || !isBindingModule(importer, opts.bindingsRoot)) {
        return null;
      }

      return target;
    },
  };
}
