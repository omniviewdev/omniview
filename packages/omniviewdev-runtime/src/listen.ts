/** Adds a listener and returns its removal. A listener added twice is held once, and either removal takes it out. */
export function addListener<T>(listeners: Set<T>, listener: NoInfer<T>): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
