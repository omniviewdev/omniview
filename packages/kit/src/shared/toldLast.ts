/**
 * By the one who is told which rows or cards are drawn, the part that told it last. A table and a grid of cards take each other's place on one page: the part that goes says nothing after the one that replaced it has spoken.
 */
export const toldLast = new WeakMap<
  (keys: readonly string[]) => void,
  { readonly current: unknown }
>();
