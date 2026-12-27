/** The editor's widgets that stand fixed over the page: the suggestions, the hover, the parameter hints and the rename field. */
const SHOWN = '.suggest-widget.visible, .monaco-hover:not(.hidden), .parameter-hints-widget.visible, .rename-box';

/**
 * Keeps those widgets with their line while what holds the editor scrolls. Monaco places them as it renders, and a scroll of the page around it is no reason for it to render: they stayed
 * where they were. Nothing is drawn again for a scroll while none is shown. Answers the function that stops it.
 */
export function followOuterScroll(container: HTMLElement, widget: { render: (forceRedraw: boolean) => void }): () => void {
  const scrolled = (event: Event) => {
    // A scroll of what holds the editor, or of the document: the editor's own scrolling places its widgets by itself.
    if (event.target instanceof Node && event.target.contains(container) && container.querySelector(SHOWN) !== null) {
      widget.render(true);
    }
  };

  const owner = container.ownerDocument;
  owner.addEventListener('scroll', scrolled, { capture: true, passive: true });
  return () => {
    owner.removeEventListener('scroll', scrolled, { capture: true });
  };
}
