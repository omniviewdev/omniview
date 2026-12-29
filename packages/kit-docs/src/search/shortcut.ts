const editable = (event: KeyboardEvent) =>
  event
    .composedPath()
    .some(
      (node) =>
        node instanceof HTMLElement &&
        (node.isContentEditable || node.matches('input, textarea, select, [role="textbox"]')),
    );

/** What a key press asks of search: `toggle` for `⌘K` and `Ctrl+K` anywhere, `open` for `/` where no field is taking text. */
export function searchShortcut(event: KeyboardEvent): 'toggle' | 'open' | undefined {
  if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey) return;
  if ((event.metaKey || event.ctrlKey) && !event.shiftKey && event.key.toLowerCase() === 'k')
    return 'toggle';
  if (event.key === '/' && !event.metaKey && !event.ctrlKey && !event.shiftKey && !editable(event))
    return 'open';
}
