// The one comparison of what a bar's item shows. It is a module of its own because it is said in two places that are not loaded together: the host's own items, which the window keeps from its first frame (`hostItems.tsx`), and the item controller, which is read after the
// first paint (`items.ts`). The validator (`itemResult.ts`) is the controller's, and the window does not carry it to compare two faces.

/** What a face is made of: members that are text, numbers and flags. */
type Face = Readonly<Record<string, unknown>>;

/** Whether two faces say the same: the members of a face are text, numbers and flags. */
export function sameFace(a: Face | undefined, b: Face | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  const keys = Object.keys(a);
  return (
    keys.length === Object.keys(b).length &&
    keys.every((key) => Object.hasOwn(b, key) && Object.is(a[key], b[key]))
  );
}
