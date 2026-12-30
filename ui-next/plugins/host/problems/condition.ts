import type { Row } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { HOST_SOURCE } from '../../../shell/panel/activity';
import type { Condition, Fixes, Severity } from '../../../shell/panel/problems/types';
import type { Subject } from '../../../shell/panel/subject';
import { FINDING_KEY } from '../../../shell/checks/words';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';

// A row of the host's list as the window draws it, in the Problems tool and on the page of the object it is of.

export function subjectOf({ subject }: Row): Subject | undefined {
  const { kind, plugin = '', connection = '', page = '', reference } = subject;
  switch (kind) {
    case 'plugin':
      return { kind, plugin };
    case 'connection':
      return { kind, plugin, connection };
    case 'page':
      return { kind: 'host', page };
    case 'resource':
      return reference === undefined || reference === null
        ? { kind: 'connection', plugin, connection }
        : {
            kind,
            plugin,
            connection,
            address: { ...reference.address, scope: reference.address.scope ?? [] },
          };
    case undefined:
    default:
      return undefined;
  }
}

/**
 * The finding a row of the checks is of (the other rows of the checks say what was not checked), or the one that a row of a run names: the run of a fix of it, or of the rollback of one. A run whose connection is
 * not listed has a subject of no connection, and names none that can be read.
 */
function findingOf({
  source,
  key,
  labels,
  subject: { plugin = '', connection = '' },
}: Row): Pick<Condition, 'finding' | 'linked'> {
  if (source === 'checks' && key.startsWith(FINDING_KEY)) {
    return { finding: { plugin, connection, id: key.slice(FINDING_KEY.length) } };
  }

  const named = source === 'actions' ? labels?.finding : undefined;

  return named === undefined || connection === ''
    ? {}
    : { finding: { plugin, connection, id: named }, linked: true };
}

const STATES: Readonly<Record<string, Condition['state']>> = {
  resolving: 'resolving',
  suppressed: 'suppressed',
  snoozed: 'snoozed',
};

/** What a person reads as where a row is from. */
export function sourceNameOf(host: HostProblems, row: Row): string {
  const owner = row.subject.plugin ?? '';
  // A finding of a check that another plugin is lent the type for is from that plugin.
  const plugin = findingOf(row) && row.sourceName ? row.sourceName : owner;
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

  return /[^aeiou]y$/i.test(one)
    ? `${one.slice(0, -1)}ies`
    : `${one}${/(?:s|x|z|ch|sh)$/i.test(one) ? 'es' : 's'}`;
}

const THING_WORDS: Readonly<Record<string, string>> = {
  missing: 'Missing',
  incomplete: 'Incomplete',
};

/** The name of a cause that is no problem, with what is wrong with it: `Missing Secret`. */
const thingLabel = (state: string | undefined, type: string): string =>
  state !== undefined && Object.hasOwn(THING_WORDS, state) ? `${THING_WORDS[state]} ${type}` : type;

/** A row of the list; `open` says of one that stands for several that they are listed under it, and `connection` is the name of its connection where the row is to say it. */
export function conditionOfRow(
  row: Row,
  sourceName: string,
  fixes: Fixes | undefined,
  open = false,
  connection?: string,
): Condition {
  const plugin = row.subject.plugin ?? '';
  const named = row.label === undefined || row.label === '' ? row.title : row.label;
  const shared = {
    severity: row.severity as Severity,
    // A cause that is no problem is named by its type: what is wrong with it is said with it.
    label: thingLabel(row.thing?.state, named),
    source: { id: plugin === '' ? HOST_SOURCE : plugin, name: sourceName },
    ...(connection === undefined
      ? {}
      : { connection, connectionOf: { plugin, key: row.subject.connection ?? '' } }),
    state: row.stale === true ? ('not confirmed' as const) : STATES[row.state],
    ...(row.snoozedUntil === undefined ? {} : { snoozedUntil: row.snoozedUntil }),
    ...(row.cause === undefined || row.cause === null
      ? {}
      : {
          cause: {
            ...(row.cause.id === undefined || row.cause.id === '' ? {} : { id: row.cause.id }),
            name: row.cause.name,
            label:
              row.cause.label === undefined
                ? undefined
                : thingLabel(row.cause.state, row.cause.label),
            probable: row.cause.probable === true,
            part: row.cause.part === true,
            reason: row.cause.reason,
          },
        }),
  };
  const head =
    row.under === undefined || row.group === undefined
      ? undefined
      : {
          id: row.group,
          count: row.under,
          owner: '',
          things: '',
          open,
          under: true,
          ...(row.underWorst === undefined || row.underWorst === ''
            ? {}
            : { worst: row.underWorst as Severity }),
        };
  // A count with nothing to open: of a muted cause, or of one that resolved, what was under it is not listed there.
  const counted = head === undefined && row.under !== undefined ? { under: row.under } : {};
  // A cause that is no problem has nothing of its own to open.
  if (row.thing !== undefined && row.thing !== null) {
    return {
      ...shared,
      ...counted,
      key: row.id,
      title: row.title === '' ? shared.label : row.title,
      target: row.targetName,
      subject: undefined,
      group: head,
    };
  }
  // A row of several has no page, sheet or fix of its own: each of its members has.

  if (row.group !== undefined && row.members !== undefined) {
    const owner = row.labels?.owner ?? '';
    const things = manyOf(row.typeName ?? '');
    return {
      ...shared,
      key: `group:${row.group}${row.stale === true || row.unknown === true ? ':unsure' : ''}`,
      title: `${shared.label}: ${String(row.members)} ${things} of ${owner}`,
      target: `${owner} \u00b7 ${String(row.members)} ${things}`,
      subject: undefined,
      group: { id: row.group, count: row.members, owner, things, open },
    };
  }

  const of = findingOf(row);
  return {
    ...shared,
    ...counted,
    key: row.id,
    title: row.title,
    target: row.targetName === undefined || row.targetName === '' ? undefined : row.targetName,
    subject: subjectOf(row),
    ...(fixes === undefined ? {} : { fixes }),
    ...(head === undefined ? {} : { group: head }),
    ...of,
    ...(row.fixable === true && of.finding !== undefined ? { fixable: true } : {}),
  };
}
