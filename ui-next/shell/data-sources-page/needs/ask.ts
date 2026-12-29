// The one channel between a page that needs a source and the Data sources page. Both are chunks of their own, so this is in neither the window's entry.

import { addListener } from '../../../listen';

/** What a page elsewhere in the window asks of this one: to add a source for a connection and go back after, or to open one. */
export type Ask =
  | {
      readonly kind: 'add';
      readonly about: { readonly plugin: string; readonly connection: string };
      readonly back: () => void;
    }
  | {
      readonly kind: 'open';
      readonly target: { readonly plugin: string; readonly connection: string };
      readonly id: string;
    };

let asked: Ask | undefined;
const heard = new Set<() => void>();

export function askDataSources(ask: Ask): void {
  asked = ask;
  for (const listener of [...heard]) {
    listener();
  }
}

/** What was asked and not yet done, once. */
export function takeAsk(): Ask | undefined {
  const ask = asked;
  asked = undefined;
  return ask;
}

export function onAsk(listener: () => void): () => void {
  return addListener(heard, listener);
}
