/** A part of the page that goes when the focus leaves it. */
export type ClosesAfterBlur = {
  /** Whether the focus is in the part now. */
  readonly holdsFocus: () => boolean;
  /** Whether the part that lost the focus is still there to close: it may have closed, or be another one, by the time this is asked. */
  readonly isOpen: () => boolean;
  readonly close: () => void;
};

/**
 * Closes a part after a blur to nothing: one task later, and only when the focus is not back. Call it in the blur; never take what had the focus out of the document in the blur itself.
 *
 * Assistive software that focuses what has the focus already makes WebKit blur it to nothing and focus it again in one go (`AccessibilityNodeObject::setFocused`), and the process of the page crashes
 * (EXC_BREAKPOINT, macOS 27) when the element is removed in between: the window loads again, and what was open in it is lost.
 */
export function closeAfterBlur({ holdsFocus, isOpen, close }: ClosesAfterBlur): void {
  // Where the window itself loses the focus, the element stays the active one: then it is no sign that the focus came back.
  const windowLeft = holdsFocus();
  setTimeout(() => {
    if (isOpen() && (windowLeft || !holdsFocus())) {
      close();
    }
  });
}
