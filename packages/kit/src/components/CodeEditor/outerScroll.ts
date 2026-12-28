/** A widget of the editor that stands fixed over the page and is shown (the suggestions, the hover, the parameter hints, the rename field, a "read-only" message), by the mark Monaco itself puts on it. */
const SHOWN = '.overflowingContentWidgets > [monaco-visible-content-widget]';

/**
 * Keeps those widgets with their line while what holds the editor scrolls. Monaco places them as it renders, and a scroll of the page around it is no reason for it to render: they stayed
 * where they were. Nothing is drawn again for a scroll while none is shown. Answers the function that stops it.
 */
export function followOuterScroll(
  container: HTMLElement,
  widget: { render: (forceRedraw: boolean) => void },
): () => void {
  const scrolled = (event: Event) => {
    // A scroll of what holds the editor, or of the document: the editor's own scrolling places its widgets by itself.
    if (
      event.target instanceof Node &&
      event.target.contains(container) &&
      container.querySelector(SHOWN) !== null
    ) {
      widget.render(true);
    }
  };

  const owner = container.ownerDocument;
  owner.addEventListener('scroll', scrolled, { capture: true, passive: true });
  return () => {
    owner.removeEventListener('scroll', scrolled, { capture: true });
  };
}
