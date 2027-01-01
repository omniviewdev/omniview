import type { BarFace, ItemPlacement } from './itemFace';

// What the window itself offers to its bars, in the words of a plugin's item: the key is the id, `watch` says again and again what the item shows, and `run` is what a press on it does. An item of the window's belongs here; one that a component has to say itself, or that opens a panel of its own, is still `hostItems.tsx`.

/** Calls `emit` whenever the value changes, until `signal` aborts. Clean up on that signal: what it returns is not used. */
export type Watch<V> = (
  emit: (value: V | null) => void,
  ctx: { readonly signal: AbortSignal },
) => void;

export type HostOffer<P extends ItemPlacement = ItemPlacement> = {
  /** Its accessible name, and its name in a menu. */
  readonly title: string;
  /** 0 to 100, 50 where it says nothing. A person's own order wins. */
  readonly order?: number;
  /** What it shows now. While it is `null` there is no such item: not in the bar, and not in Customize layout. */
  readonly watch: Watch<BarFace<P>>;
  /** What a press does. Without it the item is a mark. */
  readonly run?: () => void;
};

export type HostBars = {
  readonly status?: Readonly<Record<string, HostOffer<'status-bar'>>>;
  readonly top?: Readonly<Record<string, HostOffer<'top-bar'>>>;
};
