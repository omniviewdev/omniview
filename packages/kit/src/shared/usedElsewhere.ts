/**
 * Tells once something else is used than a surface that floats over the page: a press or the focus outside it. `holds` says what is the surface's own, its trigger with it. A press does what it does where it lands. It is heard as it goes down and before what
 * it lands on hears it: over a part that moves the window the system takes the rest of it, and no release and no click follow. Returns the way to stop.
 */
export function whenUsedElsewhere(
  doc: Document,
  holds: (node: Node) => boolean,
  away: () => void,
): () => void {
  const used = ({ target }: Event): void => {
    if (!(target instanceof Node && holds(target))) {
      away();
    }
  };

  const win = doc.defaultView;
  win?.addEventListener('pointerdown', used, true);
  doc.addEventListener('focusin', used);
  return () => {
    win?.removeEventListener('pointerdown', used, true);
    doc.removeEventListener('focusin', used);
  };
}

/** Tells once the window lost the focus, for what is there to choose from: a menu, a list. A panel in which a person types stays. A task later: what has the focus must not leave the document in the blur itself (`closeAfterBlur`). Returns the way to stop. */
export function whenWindowLeft(win: Window | null, away: () => void): () => void {
  let task: ReturnType<typeof setTimeout> | undefined;
  const left = (): void => {
    clearTimeout(task);
    task = setTimeout(away);
  };

  win?.addEventListener('blur', left);
  return () => {
    clearTimeout(task);
    win?.removeEventListener('blur', left);
  };
}
