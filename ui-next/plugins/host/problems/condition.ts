import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { HOST_SOURCE } from '../../../shell/panel/activity';
import type { Condition, FindingRef, Fixes, Severity } from '../../../shell/panel/problems/types';
import type { Subject } from '../../../shell/panel/subject';
import { FINDING_KEY } from '../checks/words';
import type { HostProblems } from './store';

// A row of the host's list as the window draws it, in the Problems tool and on the page of the object it is of.

function subjectOf({ subject }: Row): Subject | undefined {
  const { kind, plugin = '', connection = '', page = '', reference } = subject;
  switch (kind) {
    case 'plugin':
      return { kind, plugin };
    case 'connection':
      return { kind, plugin, connection };
    case 'page':
      return { kind: 'host', page };
    case 'resource':
      return reference === undefined || reference === null ? { kind: 'connection', plugin, connection } : { kind, plugin, connection, address: { ...reference.address, scope: reference.address.scope ?? [] } };
    case undefined:
    default:
      return undefined;
  }
}

/** The finding a row of the checks is of. The other rows of the checks say what was not checked. */
function findingOf({ source, key, subject: { plugin = '', connection = '' } }: Row): FindingRef | undefined {
  return source === 'checks' && key.startsWith(FINDING_KEY) ? { plugin, connection, id: key.slice(FINDING_KEY.length) } : undefined;
}

const STATES: Readonly<Record<string, Condition['state']>> = { resolving: 'resolving', suppressed: 'suppressed', snoozed: 'snoozed' };

/** What a person reads as where a row is from. */
export function sourceNameOf(host: HostProblems, row: Row): string {
  const plugin = row.subject.plugin ?? '';
  if (plugin === '') {
    return row.sourceName ?? host.nameOfPlugin('');
  }

  // A plugin that the window does not list is named by what the host says of it.
  const listed = host.nameOfPlugin(plugin);
  if (listed !== plugin) {
    return listed;
  }

  return row.sourceName === undefined || row.sourceName === '' ? plugin : row.sourceName;
}

/** The plural of a type's name, by the ends that such names have. */
function manyOf(one: string): string {
  if (one === '') {
    return 'problems';
  }

  return /[^aeiou]y$/i.test(one) ? `${one.slice(0, -1)}ies` : `${one}${/(?:s|x|z|ch|sh)$/i.test(one) ? 'es' : 's'}`;
}

/** A row of the list; `open` says of one that stands for several that they are listed under it, and `connection` is the name of its connection where the row is to say it. */
export function conditionOfRow(row: Row, sourceName: string, fixes: Fixes | undefined, open = false, connection?: string): Condition {
  const plugin = row.subject.plugin ?? '';
  const shared = {
    severity: row.severity as Severity,
    label: row.label === undefined || row.label === '' ? row.title : row.label,
    source: { id: plugin === '' ? HOST_SOURCE : plugin, name: sourceName },
    state: row.stale === true ? 'not confirmed' as const : STATES[row.state],
  };
  // A row of several has no page, sheet or fix of its own: each of its members has.
  if (row.group !== undefined && row.members !== undefined) {
    const owner = row.labels?.owner ?? '';
    const things = manyOf(row.typeName ?? '');
    return {
      ...shared,
      key: `group:${row.group}${row.stale === true || row.unknown === true ? ':unsure' : ''}`,
      title: `${shared.label}: ${String(row.members)} ${things} of ${owner}`,
      target: `${owner} \u00b7 ${String(row.members)} ${things}`,
      ...(connection === undefined ? {} : { connection }),
      subject: undefined,
      group: { id: row.group, count: row.members, owner, things, open },
    };
  }

  const finding = findingOf(row);
  const target = row.targetName === undefined || row.targetName === '' ? undefined : row.targetName;
  return {
    ...shared,
    key: row.id,
    title: row.title,
    target: target ?? connection,
    ...(connection === undefined || target === undefined || target === connection ? {} : { connection }),
    subject: subjectOf(row),
    ...(fixes === undefined ? {} : { fixes }),
    ...(finding === undefined ? {} : { finding }),
  };
}
