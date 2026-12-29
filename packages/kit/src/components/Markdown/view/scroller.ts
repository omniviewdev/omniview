// The part does not scroll: something around it does. Positions here are in the document's own space, where 0 is the top of the part, so that
// whatever stands above it on the page, and comes and goes there, is nobody's concern.

const pageOf = ({ ownerDocument: { scrollingElement, documentElement } }: Element) =>
  scrollingElement ?? documentElement;

/** The nearest element around the part that scrolls, or the page. */
export function scrollerOf(root: Element): Element {
  const view = root.ownerDocument.defaultView;
  for (let element = root.parentElement; element !== null; element = element.parentElement) {
    const overflow = view?.getComputedStyle(element).overflowY;
    if (
      (overflow === 'auto' || overflow === 'scroll') &&
      element !== root.ownerDocument.body &&
      element !== root.ownerDocument.documentElement
    ) {
      return element;
    }
  }

  return pageOf(root);
}

const isPage = (scroller: Element) => scroller === pageOf(scroller);

/** What tells of the scrolling of an element: the page's is told by its document. */
export const scrollTarget = (scroller: Element): EventTarget =>
  isPage(scroller) ? scroller.ownerDocument : scroller;

/** The top of the visible box, in the window's space. */
export const viewTop = (scroller: Element) =>
  isPage(scroller) ? 0 : scroller.getBoundingClientRect().top + scroller.clientTop;

/** How far the part is scrolled past the top of the visible box. */
export const offsetIn = (scroller: Element, root: Element) =>
  viewTop(scroller) - root.getBoundingClientRect().top;

/** The size of the visible box. The box of the page's element is the whole page. */
export const viewSize = (scroller: Element) => ({
  width: scroller.clientWidth,
  height: scroller.clientHeight,
});

/** The furthest that an element can be scrolled. */
export const endOf = (scroller: Element) => scroller.scrollHeight - scroller.clientHeight;
