/** How long a link keeps its target where it put it. The frames above a target report their heights as they load, so the page grows for a moment under the reader. */
const SETTLE_MS = 2500;

const TAKEN_OVER = ['wheel', 'touchstart', 'keydown', 'pointerdown'] as const;

/**
 * Scroll an element into view, and keep it there while the page settles: until the reader scrolls, presses a key or a button, or a few
 * seconds have passed. Returns what stops the watch.
 */
export function bringIntoView(element: Element, block: ScrollLogicalPosition): () => void {
  const bring = () => element.scrollIntoView({ block, behavior: 'instant' });
  bring();
  const observer = new ResizeObserver(bring);
  observer.observe(document.body);
  const timer = window.setTimeout(stop, SETTLE_MS);
  for (const type of TAKEN_OVER) window.addEventListener(type, stop, { passive: true });

  function stop() {
    observer.disconnect();
    window.clearTimeout(timer);
    for (const type of TAKEN_OVER) window.removeEventListener(type, stop);
  }
  return stop;
}
