import {
  admitSubject,
  dataOf,
  type SubjectV1,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { PAGE_CONTEXT_LIMITS } from '../../../shell/core/context';

// What a page published as action targets, projected for the page context: subjects, never the targets. A target is the page's own object and holds plugin data (a route, a reference, the whole record with its body), and plugin code shares the window's
// realm, so nothing of it is handed on as it is. Each projection reads own data members once (no getter runs, no inherited member, no iterator), admits the subject (`admitSubject`: the text bounded, a frozen deep copy, refused when Go would refuse it) and
// holds no more than the page context could hold, so a reader gets the address that was admitted and never reads the page's object again.

const MAX_UNITS = PAGE_CONTEXT_LIMITS.bytes;

/** The kind of resource a list page is about, as a type subject: the connection, the plugin, and the provider and type of the target. `undefined` for a target that is not one. */
export function typeSubjectOf(target: unknown): SubjectV1 | undefined {
  const members = dataOf(target, ['pluginID', 'route', 'typeTarget']);
  const typed = dataOf(members?.[2], ['provider', 'type']);
  if (members === undefined || typed === undefined) {
    return undefined;
  }

  const subject = admitSubject(
    { kind: 'type', route: members[1], plugin: members[0], provider: typed[0], type: typed[1] },
    MAX_UNITS,
  );
  return subject?.kind === 'type' ? subject : undefined;
}

/** The resource a page focused or shows, as a resource subject: its route, its reference with the incarnation, and the display name of its record as the label. Nothing else of the record. `undefined` for a target that is not one. */
export function instanceSubjectOf(target: unknown): SubjectV1 | undefined {
  const members = dataOf(target, ['route', 'reference', 'record']);
  if (members === undefined) {
    return undefined;
  }

  const name = dataOf(members[2], ['displayName'])?.[0];
  const subject = admitSubject(
    {
      kind: 'resource',
      route: members[0],
      reference: members[1],
      ...(typeof name === 'string' && name !== '' ? { label: name } : {}),
    },
    MAX_UNITS,
  );
  return subject?.kind === 'resource' ? subject : undefined;
}
