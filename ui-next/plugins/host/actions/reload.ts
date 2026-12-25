/** Loads the window's document again, and with it the parts of the app: the native window does not fetch a part that failed a second time (`graph/page.tsx` offers the same). */
export function reloadWindow(): void {
  window.location.reload();
}
