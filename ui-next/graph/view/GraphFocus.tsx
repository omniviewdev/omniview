import { useEffect, useMemo, useRef } from 'react';
import {
  sameSubject,
  type SubjectV1,
} from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { calledOf } from '@omniviewdev/runtime/api';
import { usePageContext } from '../../plugins/host/context/context';
import { selectedResourceOf, subjectOf, type FocusState } from '../core/focus';
import type { GraphRequest } from '../route';

const same = (a: SubjectV1 | undefined, b: SubjectV1 | undefined): boolean =>
  sameSubject(a, b) && a?.label === b?.label;

/**
 * Says to the window's page context what the page is focused on (`selectedResourceOf`), and nothing else: it draws nothing, and it is the one part of the page that hears the window's record, so that a change of the record draws this and not the page. `drawn` is the request
 * of the route the page is drawn for: while the tab is at a route that the model has not taken yet, nothing is said, since what is selected is of the request the page is leaving.
 *
 * The resource is decoded when the node that is selected is another object (a display or a signal that moves nothing selected makes no decode), and the focus is written when it is another subject or has another name. It is let go of when the page is: a page that is
 * released while its tab is kept hidden leaves no focus behind. A page the tab has left writes nothing (`usePageContext`).
 */
export function GraphFocus({
  state,
  drawn,
}: {
  readonly state: FocusState;
  readonly drawn: GraphRequest;
}) {
  const { setFocus } = usePageContext();
  const resource = selectedResourceOf(state, drawn);
  const called =
    resource !== undefined && state.inspector?.kind === 'node'
      ? calledOf(state.inspector.node).name
      : undefined;
  const focus = useMemo(
    () => (resource === undefined ? undefined : subjectOf(resource, called)),
    [resource, called],
  );
  const written = useRef<SubjectV1 | undefined>(undefined);
  useEffect(() => {
    if (!same(written.current, focus)) {
      written.current = focus;
      setFocus(focus);
    }
  }, [setFocus, focus]);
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
