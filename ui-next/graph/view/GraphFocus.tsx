import { useEffect, useRef } from 'react';
import { sameSubject, type SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { usePageContext } from '../../plugins/host/context';
import { focusOf } from '../core/focus';
import type { GraphSnapshot } from '../core/model';

const same = (a: SubjectV1 | undefined, b: SubjectV1 | undefined): boolean => sameSubject(a, b) && a?.label === b?.label;

/**
 * Says to the window's page context what the page is focused on (`focusOf`), and nothing else: it draws nothing, and it is the one part of the page that hears the window's record, so that a change of the record draws this and not the page. The focus is written when the
 * selection moves to another resource, never for a change that leaves it where it was, and it is let go of when the page is: a page that is released while its tab is kept hidden leaves no focus behind. A page the tab has left writes nothing (`usePageContext`).
 */
export function GraphFocus({ state }: { readonly state: Pick<GraphSnapshot, 'request' | 'selection' | 'inspector'> }) {
  const { setFocus } = usePageContext();
  const written = useRef<SubjectV1 | undefined>(undefined);
  useEffect(() => {
    const next = focusOf(state);
    if (!same(written.current, next)) {
      written.current = next;
      setFocus(next);
    }
  }, [setFocus, state]);
  useEffect(
    () => () => {
      if (written.current !== undefined) {
        written.current = undefined;
        setFocus(undefined);
      }
    },
    [setFocus],
  );
  return null;
}
