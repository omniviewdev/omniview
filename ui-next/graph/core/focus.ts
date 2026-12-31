import {
  boundedLabel,
  subjectFromJSON,
  type SubjectV1,
} from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { sameRequest, type GraphRequest } from '../route';
import type { NodeInspector } from './inspector';
import type { GraphSnapshot } from './model';

/** What the focus is read from: the page's own selection and what says whether what is drawn can be taken as the graph now. */
export type FocusState = Pick<
  GraphSnapshot,
  'request' | 'selection' | 'inspector' | 'following' | 'current' | 'compare'
>;

/** The resource of a node of the scene, as the model holds it. */
export type FocusedResource = NodeInspector['node']['resource'];

/**
 * The resource of the node that is selected, when it is one that the page can say it is on: a resource that exists now, as the graph that is read now says. Nothing is decoded here; it is the object the scene holds, so that a caller can tell by its identity
 * whether the selection moved.
 *
 * None unless `drawn`, the request of the route the page is drawn for, is the one the model holds: the page host moves the tab before the page has handed the new route to the model, and what is selected then is of the request it leaves.
 * None unless the page follows now (`following`: a graph of a fixed time stops following what happens after it, and a record has no time to say) and what is drawn is current (`current`: the last read answered, the page was told of changes since, none is owed).
 * None for what names no resource the person is on: nothing selected (the inspector then shows the centre, which is not a selection), a relationship, a stub (a resource the window may not read, with no address), a resource that is gone or was replaced,
 * one that only a relationship names (`unresolved`: a name and no state) and one that was last known (`unobserved`). On a comparison that ends now, none for what is not known to be there now: what only the earlier time held (marked removed), what is in one read
 * only because the other could not observe it (`unknown`), and what is there as two objects (`replaced`).
 * None for a node of another plugin than the page's: a resource subject names no plugin, so the record would read it as one of the page's own.
 */
export function selectedResourceOf(
  state: FocusState,
  drawn: GraphRequest,
): FocusedResource | undefined {
  const { request, selection, inspector, following, current, compare } = state;
  if (
    !sameRequest(request, drawn) ||
    !following ||
    !current ||
    selection?.kind !== 'node' ||
    inspector?.kind !== 'node'
  ) {
    return undefined;
  }

  const { node } = inspector;
  if (
    node.state !== 'live' ||
    node.unresolved ||
    node.unobserved ||
    node.resource.pluginID !== request.plugin
  ) {
    return undefined;
  }

  if (request.compare !== undefined) {
    if (compare.view.kind !== 'ready') {
      return undefined;
    }

    const { data } = compare.view;
    if (
      data.unknown.has(node.id) ||
      data.replaced.has(node.id) ||
      data.marks.nodes.get(node.id) === 'removed'
    ) {
      return undefined;
    }
  }

  return node.resource;
}

/**
 * The subject of a resource of the scene, in the route its own node came with, so a node that a link brought from another connection names that connection (the record allows it for this page alone), labelled with its name. The node's data is read once, as the
 * hub's JSON of a subject; what comes out is a copy that holds none of the node.
 */
export function subjectOf(resource: FocusedResource, called?: string): SubjectV1 | undefined {
  const subject = subjectFromJSON({ route: resource.route, reference: resource.reference });
  if (subject?.kind !== 'resource') {
    return undefined;
  }

  const label = boundedLabel(called ?? subject.reference.address.id);
  return label === undefined ? subject : { ...subject, label };
}

/** What the Graph page says it is focused on, for the window's page context (`selectedResourceOf`, `subjectOf`). */
export function focusOf(state: FocusState, drawn: GraphRequest): SubjectV1 | undefined {
  const resource = selectedResourceOf(state, drawn);
  return resource === undefined ? undefined : subjectOf(resource);
}
