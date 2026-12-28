import { Fragment, useEffect, useState, type ReactNode } from 'react';

// A keyed list whose part that leaves stays one commit more, drawn empty, inside its own `around`. What the part's content throws as it is taken away is then caught by a boundary of that part: the one around the list does not hear of it, and starts none
// of the others anew.

export type StayingPart = { readonly key: string; readonly node: ReactNode };

const NONE: readonly string[] = [];

/** `around` is what each part stands in; for one that is leaving it is given no content and no item. */
export function Staying<Item extends StayingPart>({
  items,
  around,
}: {
  readonly items: readonly Item[];
  readonly around: (content: ReactNode, item: Item | undefined) => ReactNode;
}) {
  const [keys, setKeys] = useState(NONE);
  const [leaving, setLeaving] = useState(NONE);
  const now = items.map((item) => item.key);
  if (now.length !== keys.length || now.some((key, at) => key !== keys[at])) {
    const gone = [...leaving, ...keys].filter(
      (key, at, all) => !now.includes(key) && all.indexOf(key) === at,
    );
    setKeys(now);
    setLeaving(gone.length === 0 ? NONE : gone);
  }

  // A turn later: what left has been taken away by then, and its boundary has heard what that threw.
  useEffect(() => {
    if (leaving.length === 0) {
      return undefined;
    }

    const dropped = setTimeout(setLeaving, 0, NONE);
    return () => {
      clearTimeout(dropped);
    };
  }, [leaving]);
  return (
    <>
      {[
        ...items.map((item) => <Fragment key={item.key}>{around(item.node, item)}</Fragment>),
        ...leaving.map((key) => <Fragment key={key}>{around(null, undefined)}</Fragment>),
      ]}
    </>
  );
}
