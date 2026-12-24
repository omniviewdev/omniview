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

export function conditionOfRow(row: Row, sourceName: string, fixes: Fixes | undefined): Condition {
  const plugin = row.subject.plugin ?? '';
  const finding = findingOf(row);
  return {
    key: row.id,
    severity: row.severity as Severity,
    label: row.label === undefined || row.label === '' ? row.title : row.label,
    title: row.title,
    source: { id: plugin === '' ? HOST_SOURCE : plugin, name: sourceName },
    target: row.targetName === undefined || row.targetName === '' ? undefined : row.targetName,
    subject: subjectOf(row),
    state: row.stale === true ? 'not confirmed' : STATES[row.state],
    ...(fixes === undefined ? {} : { fixes }),
    ...(finding === undefined ? {} : { finding }),
  };
}
