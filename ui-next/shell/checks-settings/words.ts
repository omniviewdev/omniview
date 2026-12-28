import type {
  Check,
  CoverageAnswer,
  Suppression,
} from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import type { ResourceAddress } from '../../../packages/omniviewdev-runtime/src/resource/v2/domain';
import { causeWords, notCheckedWords, REASONS, timeWords } from '../../plugins/host/checks/words';

// The words of the Checks page. What a plugin wrote (a title, an id, a type, a refusal) is said as it is, as text.

/** The ids of the host's actions that only this page runs. */
export const SETTINGS_ACTIONS = {
  setParams: 'omniview/checks.set_params.v1',
  reenable: 'omniview/checks.reenable.v1',
  resetSettings: 'omniview/checks.reset_settings.v1',
} as const;

const said = (words: Readonly<Record<string, string>>, word: string): string =>
  Object.hasOwn(words, word) ? words[word] : word;

const STOPPED = {
  breaches: 'it took too much',
  findings: 'it found too many things',
  budget: 'the checks of its plugin found too many things',
};
export const stoppedWords = (cause: string): string => said(STOPPED, cause);

const REFUSALS = {
  provider: 'it is for another provider',
  params: 'it does not accept the values set for it',
};

/** What a check does on the connection. A stop says more than a switch that is off, and a refusal more than one that is on. */
export function stateWords(check: Check, { quarantines, rows }: CoverageAnswer): string {
  const stopped = quarantines.find((one) => one.check === check.id);
  if (stopped !== undefined) {
    return `Stopped: ${stoppedWords(stopped.cause)}`;
  }

  if (!check.enabled) {
    return 'Off';
  }

  if (check.refusals !== undefined && check.refusals.length > 0) {
    return `Does not run: ${check.refusals.map((one) => said(REFUSALS, one)).join(', ')}`;
  }

  return rows.some((row) => row.check === check.id && row.refused.length > 0)
    ? 'Judges nothing of some types'
    : 'On';
}

export const readsWords = ({ type, needs, clock, by }: Check): string =>
  [
    type,
    needs?.join(', '),
    clock === undefined || clock === '' ? undefined : `every ${clock}`,
    by === undefined || by === '' ? undefined : `from ${by}`,
  ]
    .filter((one) => one !== undefined && one !== '')
    .join(' · ');

/** Why a check of another plugin does not run on a type. */
const UNLENT = {
  'not-lent': 'the type is not shared',
  'not-followed': 'nothing else reads what it needs',
  'not-asked': 'the plugin does not ask to read the type',
  'reads-signals': 'it reads signals, which are not shared',
  'reads-facts': 'it reads a fact that is not shared',
};

const SOURCES = {
  'no-provider': 'the plugin of the connection serves no signals',
  'not-connected': 'a saved source is not connected',
  denied: 'access to it was refused',
  unavailable: 'it could not be read',
  'over-limit': 'the host reads no more in the background',
  unsupported: 'the host does not read it',
  waiting: 'it has not been read yet',
  incomplete: 'only part of it was read',
};

export type Line = { readonly key: string; readonly text: string };

/** Everything the host says was not checked or not judged on a connection that is read. */
export function leftOut({
  types,
  turnedOff,
  skipped,
  rows,
  sources,
  notRun,
  stale,
  passes,
  off,
  unread = '',
}: CoverageAnswer): readonly Line[] {
  const lines: Line[] = [];
  const add = (key: string, text: string): void => {
    lines.push({ key, text });
  };

  if (!off && unread === '' && passes === 0) {
    add('passes', 'No full check has finished yet.');
  }

  if (stale) {
    add('stale', 'Some types were listed again and not checked since.');
  }

  for (const { type, reason } of types) {
    add(`type:${type}`, `${type}: ${notCheckedWords({ of: 'type', reason })}`);
  }

  for (const type of turnedOff) {
    add(`off:${type}`, `${type}: ${notCheckedWords({ of: 'type', reason: 'turned-off' })}`);
  }

  for (const { type, check, reason } of notRun) {
    add(`unlent:${type}\n${check}`, `${check} did not run on ${type}: ${said(UNLENT, reason)}`);
  }

  for (const { type, checks } of skipped) {
    add(
      `skipped:${type}`,
      `${type} is sensitive. These checks do not judge it: ${checks.join(', ')}`,
    );
  }

  for (const row of rows) {
    const key = `${row.type}\n${row.check}`;
    if (row.refused.length > 0) {
      add(
        `refused:${key}`,
        `${row.check} judges no object of ${row.type}: ${row.refused.join(', ')}`,
      );
    }

    const unknown = Object.entries(row.unknown).filter(([, count]) => (count ?? 0) > 0);
    if (unknown.length > 0) {
      const total = unknown.reduce((sum, [, count]) => sum + (count ?? 0), 0);
      // The host counts the objects that the check cannot decide of now.
      add(
        `unknown:${key}`,
        `${row.check} cannot decide for ${String(total)} of ${row.type}: ${unknown.map(([cause, count]) => `${causeWords(cause)} (${String(count)})`).join(', ')}`,
      );
    }

    if (row.skipped > 0) {
      add(
        `over:${key}`,
        `${row.check} did not reach ${String(row.skipped)} of ${row.type} in the last full check: it took too much`,
      );
    }
  }

  for (const source of sources) {
    add(
      `source:${source.check ?? ''}\n${source.binding ?? ''}\n${source.reason}\n${source.connection ?? ''}`,
      source.check === undefined || source.check === ''
        ? `A saved source is not connected: ${source.plugin ?? ''} ${source.connection ?? ''}`
        : `${source.check} cannot read ${source.binding ?? ''} (${source.kind}): ${said(SOURCES, source.reason)}`,
    );
  }

  return lines;
}

function objectWords({ type, id, scope }: ResourceAddress): string {
  const within = (scope ?? []).map(({ dimension, value }) => `${dimension} ${value}`).join(', ');
  return within === '' ? `${type} ${id}` : `${type} ${id} (${within})`;
}

function hides({ scope, check, dimension, value, finding, object }: Suppression): string {
  const on =
    object === undefined || object === null ? undefined : objectWords(object as ResourceAddress);
  return said(
    {
      finding:
        on === undefined
          ? `One finding with no object now: ${finding ?? ''}`
          : `${check ?? ''} on ${on}, this finding only`,
      subject: `Every finding on ${on ?? 'an object with no finding now'}`,
      check: `One check: ${check ?? ''}`,
      'check-in': `One check where ${dimension ?? ''} is ${value ?? ''}: ${check ?? ''}`,
      connection: 'Every finding on the connection',
    },
    scope,
  );
}

export function suppressionWords(one: Suppression): string {
  const ends = timeWords(one.expires);
  return [
    hides(one),
    one.reason === undefined || one.reason === ''
      ? undefined
      : (REASONS.find(({ value }) => value === one.reason)?.label ?? one.reason),
    one.note,
    ends === undefined ? 'Until you remove it' : `Until ${ends}`,
  ]
    .filter((part) => part !== undefined && part !== '')
    .join(' · ');
}
