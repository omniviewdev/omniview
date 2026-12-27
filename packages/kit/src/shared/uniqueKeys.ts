/**
 * The keys of one drawing of a list: each item is keyed by its name, and a second item of the same name by its place among the items of that name. A list that a plugin sends may name two items alike, and React does not take away every child of one
 * key: old rows would stay. A key never depends on the item's place in the list, so taking an item away before another never renames it: React keeps the other's subtree, and the focus in it.
 */
export function uniqueKeys(): (name: string) => string {
  const seen = new Map<string, number>();
  return (name) => {
    const nth = seen.get(name) ?? 0;
    seen.set(name, nth + 1);
    return nth === 0 ? name : `${name}\u0000${String(nth)}`;
  };
}
