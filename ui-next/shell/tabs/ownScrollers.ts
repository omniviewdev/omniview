/** What the kit's base styles read (`data-ov-scrolls`): a scroller that says nothing of itself, and that the page host found at the edge of its page. */
const FOUND = 'found';
const MARK = 'data-ov-scrolls';
/** One whose own width is that of its frame, so that a margin does not make it wider. */
const FULL = 'data-ov-full';
/** The padding the page itself gave the scroller at its end, which the lane is taken from. */
const OWN_END = '--_own-end';
/** A part of the kit answers for its own edges, and what a person types in is no view. */
const NOT_A_VIEW = `[${MARK}], [data-ov-part], textarea`;
/** How far a page nests its frame: what is deeper is no frame of the page. */
const DEPTH = 16;

const near = (a: number, b: number) => Math.abs(a - b) <= 1;

function unmark(element: HTMLElement): void {
  element.removeAttribute(MARK);
  element.removeAttribute(FULL);
  element.style.removeProperty(OWN_END);
}

const found = (root: Element) => root.querySelectorAll<HTMLElement>(`[${MARK}='${FOUND}']`);

/** Marks what scrolls at the right edge `edge`, from `element` down: the outermost scroller of each branch, and nothing in it. */
function search(element: Element, edge: number, inset: number, depth: number): void {
  for (const child of element.children) {
    if (!(child instanceof HTMLElement)) {
      continue;
    }

    const style = getComputedStyle(child);
    if (style.display === 'contents') {
      search(child, edge, inset, depth);
      continue;
    }

    if (!near(child.getBoundingClientRect().right, edge)) {
      continue;
    }

    if (child.hasAttribute('data-ov-inset')) {
      const end = parseFloat(style.paddingInlineEnd) || 0;
      search(child, edge - end, inset + end, depth - 1);
      continue;
    }

    const scrolls = /auto|scroll/.test(style.overflowY);
    if (scrolls && !child.matches(NOT_A_VIEW)) {
      const own = parseFloat(style.paddingInlineEnd) || 0;
      // With no room for the lane beside its content (a canvas from edge to edge) it stays as it is.
      if (own + inset > 0) {
        // oxlint-disable-next-line kit/no-runtime-style-write -- the element is a plugin's: no render of ours binds a value on it
        child.style.setProperty(OWN_END, `${String(own)}px`);
        child.setAttribute(MARK, FOUND);
        found(child).forEach(unmark);
        // A page that says it in an inline style has the last word: it stays as it is, whole.
        if (getComputedStyle(child).overflowY !== 'scroll') {
          unmark(child);
        } else if (inset > 0 && near(child.getBoundingClientRect().right, edge)) {
          child.setAttribute(FULL, '');
        }
      }
    }

    // What clips keeps a lane out of the inset of its frame.
    if (!scrolls && depth > 1 && (inset === 0 || style.overflowX === 'visible')) {
      search(child, edge, inset, depth - 1);
    }
  }
}

/**
 * Finds the scrollers that a page draws itself, and gives each the lane of a view: a plugin that was published before the frame had one is drawn with equal edges as the host's own pages are. It follows the page as it changes, before the paint.
 * Answers the stop, which leaves the marks: they are the page's while it is hidden.
 */
export function followOwnScrollers(slot: HTMLElement): () => void {
  const read = () => {
    const box = slot.getBoundingClientRect();
    if (box.width === 0) {
      return;
    }

    const style = getComputedStyle(slot);
    const inset = parseFloat(style.paddingInlineEnd) || 0;
    search(slot, box.right - inset, inset, DEPTH);
  };
  const mutations = new MutationObserver((records) => {
    // The rows of a list come and go in what has its lane already.
    if (
      records.some(
        ({ target }) => target instanceof Element && target.closest(`[${MARK}]`) === null,
      )
    ) {
      read();
    }
  });
  mutations.observe(slot, { childList: true, subtree: true });
  // Another size can make another part of the page the one that scrolls. The first report is the first reading.
  const sizes = new ResizeObserver(() => {
    found(slot).forEach(unmark);
    read();
  });
  sizes.observe(slot);
  return () => {
    mutations.disconnect();
    sizes.disconnect();
  };
}
