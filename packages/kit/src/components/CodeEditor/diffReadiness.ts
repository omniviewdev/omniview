export type DiffReadiness = 'pending' | 'ready' | 'unavailable';

function observe(value: unknown, property: PropertyKey): unknown {
  if (typeof value !== 'object' || value === null) {
    return undefined;
  }

  const observable: unknown = Reflect.get(value, property);
  if (typeof observable === 'object' && observable !== null && 'get' in observable && typeof observable.get === 'function') {
    return observable.get();
  }

  return undefined;
}

/** Monaco 0.52 exposes approximate results in getLineChanges. Inspect the pinned result and fail closed if its shape changes. */
export function diffReadiness(widget: unknown, lines: readonly unknown[] | null): DiffReadiness {
  if (lines === null) {
    return 'pending';
  }

  const model = observe(widget, '_diffModel');
  if (observe(model, 'isDiffUpToDate') === false) {
    return 'pending';
  }

  const diff = observe(model, 'diff');
  return observe(model, 'isDiffUpToDate') === true && typeof diff === 'object' && diff !== null &&
    'quitEarly' in diff && diff.quitEarly === false ? 'ready' : 'unavailable';
}
