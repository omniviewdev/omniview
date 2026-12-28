// What the generated Wails binding modules import in place of `@wailsio/runtime` (tracedWailsCall.ts redirects them, and only
// them): the runtime's whole API, with a `Call` whose `ByID` goes through the binding tracer once boot.ts installs it.
// Every generated method body is `return $Call.ByID(<id>, …)`, so this one function sees every binding call the page makes,
// the runtime package's hand-written wrappers and plugins' calls through the shared runtime included, without touching a
// call site. Code that imports `@wailsio/runtime` itself keeps the untouched `Call`.
//
// Until a tracer is installed, and whenever the tracer is off, `ByID` is the runtime's own.

import { Call as RuntimeCall } from '@wailsio/runtime';

export * from '@wailsio/runtime';

type CallById = (methodID: number, ...args: unknown[]) => unknown;

let traced: CallById | undefined;

function tracedById(methodID: number, ...args: unknown[]): unknown {
  return (traced ?? RuntimeCall.ByID)(methodID, ...args);
}

/** The runtime's `Call` object, `ByID` excepted. A binding's `$Call.ByID(…)` result keeps its type (a CancellablePromise). */
/* oxlint-disable conventions/naming-convention -- `ByID` is Wails' name, which the generated bindings call */
export const Call: typeof RuntimeCall = Object.freeze({
  ...RuntimeCall,
  ByID: tracedById as typeof RuntimeCall.ByID,
});
/* oxlint-enable conventions/naming-convention */

/**
 * Installs the tracer once: `wrap` gets the runtime's own `ByID` and returns the traced one. A second install while one stands
 * is refused (false), so two telemetry installs cannot stack two tracers on one call. The returned function uninstalls.
 */
export function installCallTracer(wrap: (byID: CallById) => CallById): {
  installed: boolean;
  uninstall: () => void;
} {
  if (traced) {
    return { installed: false, uninstall: () => undefined };
  }

  const mine = wrap(RuntimeCall.ByID as CallById);
  traced = mine;
  return {
    installed: true,
    uninstall: () => {
      if (traced === mine) {
        traced = undefined;
      }
    },
  };
}
