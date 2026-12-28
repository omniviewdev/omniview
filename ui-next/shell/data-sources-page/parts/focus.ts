/** A view that opens takes the focus, so that it is said. A switch of the layout opens no view: the focus stays on the switch. */
export function takeFocus(element: HTMLElement | null | undefined): void {
  if (
    element !== null &&
    element !== undefined &&
    (document.activeElement?.closest('[data-ov-layout-switch]') ?? null) === null
  ) {
    element.focus({ preventScroll: true });
  }
}
