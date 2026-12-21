import { boundedLabel, subjectFromJSON, type SubjectV1 } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { GraphSnapshot } from './model';

/**
 * What the Graph page says it is focused on, for the window's page context: the resource of the node that is selected on the canvas, in the route its own node came with, so a node that a link brought from another connection names that connection (the record
 * allows it for this page alone). It is the page's own selection (`GraphSnapshot.selection`) and nothing of the canvas.
 *
 * None for what names no resource the person is on: nothing selected (the inspector then shows the centre, which is not a selection), a relationship, a stub (a resource the window may not read, with no address), and a resource that is gone or was replaced.
 * None for a node of another plugin than the page's: a resource subject names no plugin, so the record would read it as one of the page's own.
 */
export function focusOf(state: Pick<GraphSnapshot, 'request' | 'selection' | 'inspector'>): SubjectV1 | undefined {
  const { request, selection, inspector } = state;
  if (selection?.kind !== 'node' || inspector?.kind !== 'node' || inspector.node.state !== 'live') {
    return undefined;
  }

  const { resource } = inspector.node;
  if (resource.pluginID !== request.plugin) {
    return undefined;
  }

  // The node's own data is read once, as the hub's JSON of a subject; what comes out is a copy the page holds nothing of.
  const subject = subjectFromJSON({ route: resource.route, reference: resource.reference });
  if (subject?.kind !== 'resource') {
    return undefined;
  }

  const label = boundedLabel(subject.reference.address.id);
  return label === undefined ? subject : { ...subject, label };
}
