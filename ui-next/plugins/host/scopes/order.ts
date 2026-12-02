// The one order of values A to Z: numbers by value and case ignored ("zone2" before "zone10", "north" before "South"). Values that differ only in case still have one order, so a list never depends on the order the backend gave it in.

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

export function compareValues(a: string, b: string): number {
  return collator.compare(a, b) || (a < b ? -1 : a > b ? 1 : 0);
}
