import { failureText } from '../../core/failure';
import { cleanText } from '../../core/fields/text';
import { HOST_SOURCE, subjectOf, type ActivityRecordLike, type SourceResolver } from '../activity';
import type { Operation } from './types';

// What a plugin tells is its own text: it is cleaned, bounded and drawn as text, it stands under the name of the plugin, and it goes nowhere but to a page that the window has.

const TITLE = 300;
const TEXT = 2000;
const NAME = 60;

/** What stands in the place of a name that nobody vouches for. */
export const UNKNOWN_PLUGIN = 'Unknown plugin';
const NOBODY: Operation['source'] = { id: 'unknown-plugin', name: UNKNOWN_PLUGIN };

const WITHOUT_INK = /\p{Default_Ignorable_Code_Point}/gu;
/** A name with a letter or a digit that is drawn. */
const isDrawn = (name: string): boolean => /[\p{L}\p{N}]/u.test(name.replace(WITHOUT_INK, ''));

/** No name of another alphabet, whose letters may be drawn as ours, and none that has the name of the app in it, also with a digit for a letter. */
const isPlain = (name: string): boolean =>
  /^[\x20-\x7E]+$/u.test(name) &&
  !name
    .toLowerCase()
    .replaceAll('0', 'o')
    .replace(/[1l|!]/gu, 'i')
    .replace(/[^a-z]/gu, '')
    .includes('omniview');

/** The ids that the app has for itself. No plugin is installed under one. */
const OURS: ReadonlySet<string> = new Set(['omniview', HOST_SOURCE]);

/** An id says itself, and that it is a plugin's where it could pass for the app's. */
const idNamed = (id: string): string => {
  const own = cleanText(id, NAME);
  return isPlain(own) ? own : `Plugin ${own}`;
};

/** A plugin as a list says it: by the name it chose. One that could pass for another's stands behind the id, which is then what a narrow place keeps. */
function pluginNamed(id: string, resolve: SourceResolver): Operation['source'] {
  const name = cleanText(resolve.plugin(id).name, NAME);
  const own = idNamed(id);
  return {
    id,
    name:
      !isDrawn(name) || name === cleanText(id, NAME)
        ? own
        : isPlain(name)
          ? name
          : `${own} (${name})`,
  };
}

/** Whose a record is. It is Omniview's only where the host says that it came from itself: an id is what somebody gave, and a page proves none. */
export function sourceNamed(
  { via, page = '', source: { pluginID = '' } }: ActivityRecordLike,
  resolve: SourceResolver,
): Operation['source'] {
  // Omniview's own actions are of the plugin that no plugin can be.
  if (via === 'host' && (pluginID === '' || pluginID === 'omniview')) {
    return { ...resolve.plugin(undefined), isHost: true };
  }

  if (pluginID !== '') {
    return pluginNamed(pluginID, resolve);
  }

  if (page === '' || OURS.has(page.toLowerCase())) {
    return NOBODY;
  }

  const source = pluginNamed(page, resolve);
  return resolve.opens?.(page) === false && source.name === idNamed(page)
    ? { id: page, name: `${source.name} (not installed)` }
    : source;
}

const STATES = {
  error: 'failed',
  warning: 'unknown',
  info: 'succeeded',
  success: 'succeeded',
} as const;

/** A message as a row of the list. */
export function rowOfMessage(record: ActivityRecordLike, resolve: SourceResolver): Operation {
  const { title, message, details } = record.presentation;
  const said = [message, details].find((text) => text !== undefined && text.trim() !== '');
  const cause = said === undefined ? undefined : failureText(cleanText(said, TEXT));
  const raw =
    cause?.raw ?? (details !== undefined && details !== said ? cleanText(details, TEXT) : '');
  const severity = Object.hasOwn(STATES, record.severity) ? record.severity : 'info';
  const source = sourceNamed(record, resolve);
  const name = cleanText(title, TITLE);
  const isDealt = record.visibility.toastDismissed === true;
  const plugin = record.source.pluginID === '' ? undefined : record.source.pluginID;
  const connection = record.source.connectionID;
  const target =
    connection === undefined || (plugin ?? record.page) === undefined
      ? undefined
      : resolve.connection(plugin ?? record.page ?? '', connection);
  return {
    id: record.id,
    told: {
      severity,
      times: Math.max(1, record.count ?? 1),
      isNew: !isDealt && !record.visibility.read,
      ...(record.via === 'host' ? {} : { pile: [source.id, severity, record.via ?? ''].join('|') }),
    },
    // The host takes no message without a title: it left out the texts, as it does where the call for them failed.
    title:
      title === ''
        ? 'Text could not be read'
        : /\S/u.test(name.replace(WITHOUT_INK, ''))
          ? name
          : 'No title',
    actorLabel: undefined,
    own: record.via !== 'host',
    state: STATES[severity],
    active: false,
    progress: undefined,
    source,
    target,
    ...(plugin === undefined || connection === undefined || target === undefined
      ? {}
      : { connection: { kind: 'connection', plugin, connection } }),
    startedAt: Date.parse(record.createdAt),
    endedAt: Date.parse(record.repeatedAt ?? record.createdAt),
    dealt: isDealt,
    cancel: 'none',
    unread:
      isDealt || record.visibility.read || (severity !== 'error' && severity !== 'warning')
        ? undefined
        : severity,
    subject: subjectOf(record.source, resolve, record.presentation.actions),
    message: cause?.text,
    ...(raw === '' ? {} : { raw }),
  };
}
