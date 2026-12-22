import { use, useMemo, type ReactNode, type RefObject } from 'react';
import { createTargetStore, SearchShortcutContext } from './searchShortcut';

export type SearchShortcutProviderProps = {
  /** The key that reaches the surface's search field, as a chord of the SDK's grammar (`/`, `Mod+K`), the same as `KeyHint` takes. Absent: no field shows a hint. */
  readonly keys: string | undefined;
  /** The element of the surface: the one the key handler passes to `focusSearch`. */
  readonly root: RefObject<Element | null>;
  readonly children: ReactNode;
};

/**
 * Says that the search field of a surface is reachable by a key. The `SearchField` inside it that `focusSearch(root)` would focus shows the key as a keycap and carries `aria-keyshortcuts`; no other field does.
 * It draws nothing and binds no key: the caller handles the key. The nearest provider around a field is the one it follows.
 * @category Inputs
 * @icon search
 */
export function SearchShortcutProvider({ keys, root, children }: SearchShortcutProviderProps) {
  const parent = use(SearchShortcutContext)?.store;
  const store = useMemo(() => createTargetStore(root, parent), [root, parent]);
  const scope = useMemo(() => ({ keys, store }), [keys, store]);
  return <SearchShortcutContext value={scope}>{children}</SearchShortcutContext>;
}
