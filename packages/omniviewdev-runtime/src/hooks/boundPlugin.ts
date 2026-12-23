import { useContext } from 'react';
import { PluginContext } from '../context/plugins/PluginContext';

// Who a hook is called for. A plugin's bundle is loaded for one plugin, and what the window hands it (`boundTo`, `ui-next/plugins/boundCalls.ts`) acts for that plugin wherever in the window its code renders: under the context of another plugin, or in
// a root of its own. No entry of the runtime exports this module.

/** The plugin of the bound call that is running. A call runs from its start to its end with nothing of another in between, so one holds. */
let bound: string | undefined;

/** `call`, made for `pluginID`: every plugin that a hook resolves while it runs is this one, whatever context it renders under and whatever it is passed. */
export function boundTo<F extends (...args: never[]) => unknown>(pluginID: string, call: F): F {
  const made = (...args: never[]): unknown => {
    const held = bound;
    bound = pluginID;
    try {
      return call(...args);
    } finally {
      bound = held;
    }
  };
  return made as F;
}

/** The end of the load whose call is running, where its code was given one. */
let ending: AbortSignal | undefined;

/** `call`, made for a load that ends with `signal`: what a hook opens while it runs is closed when that load ends, though its view still stands. */
export function endingWith<Result>(signal: AbortSignal, call: () => Result): Result {
  const held = ending;
  ending = signal;
  try {
    return call();
  } finally {
    ending = held;
  }
}

export function endingSignal(): AbortSignal | undefined {
  return ending;
}

/** The plugin that the render is for: the bound one, else the one of the plugin context, where there is either. */
export function useOwnerPluginId(): string | undefined {
  const context = useContext(PluginContext);
  return bound ?? context?.pluginId;
}
