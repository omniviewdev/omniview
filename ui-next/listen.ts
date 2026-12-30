// A pure leaf with no imports: the model folders' closed import lists allow it (`.oxlintrc.json`).

/** Adds a listener and returns its removal. A listener added twice is held once, and either removal takes it out. */
export function addListener<T>(listeners: Set<T>, listener: NoInfer<T>): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/** Calls every listener held now. One that is added while they run is not called, and one that is removed is still called. A throw stops the rest. */
export function tellAll<A extends unknown[]>(
  listeners: ReadonlySet<(...args: A) => void>,
  ...args: A
): void {
  for (const listener of [...listeners]) {
    listener(...args);
  }
}

/** As `tellAll`, but a listener that was removed while the others ran is not called. */
export function tellPresent<A extends unknown[]>(
  listeners: ReadonlySet<(...args: A) => void>,
  ...args: A
): void {
  for (const listener of [...listeners]) {
    if (listeners.has(listener)) {
      listener(...args);
    }
  }
}
