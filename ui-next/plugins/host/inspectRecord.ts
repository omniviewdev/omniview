import { isIconName, type IconName, type InspectorPanelMenu, type InspectorPanelNotice, type InspectorPanelRow, type NoticeTone, type PageHeaderState, type StatusRole } from '@omniviewdev/kit';
import { line } from '../../shell/core/notices/text';

// What a custom page's quick view is admitted as (LH4c, `CustomPageContextV1.inspector.show`, `InspectRecordV1` in the contract). The record is plugin data, read as such and never trusted to its type: every text goes through the host's text gate (`line`: one line, escapes, control and format
// characters out) and has a bound, every count has one, and a record that fails anywhere is refused whole with the reason, so that a half of one is never drawn. What comes out is the plain data the kit's `InspectorPanel` takes, built here and never the page's own object; the only functions in it are
// the page's own callbacks, which the host holds to the page (`inspectors.ts`).

/** The bounds, stated in `InspectRecordV1`: characters of the text the plugin gave, and counts. A text is refused when it is longer, never cut. */
export const LIMITS = { title: 120, label: 40, value: 512, item: 64, key: 256, rows: 24, items: 16 } as const;

/** The glyph of a record whose `icon` is text that the kit's registry does not name, as for a tab's glyph. */
const FALLBACK_ICON: IconName = 'box';
/** The closed sets, written so that the compiler holds them to the kit's types. */
const ROLES: Readonly<Record<StatusRole, true>> = { healthy: true, running: true, progress: true, attention: true, error: true, stopped: true, info: true };
const TONES: Readonly<Record<NoticeTone, true>> = { info: true, success: true, warning: true, error: true };

/** A record the host holds: nothing in it is the page's but its two callbacks. */
export type AdmittedRecord = {
  readonly title: string;
  readonly icon: IconName | undefined;
  readonly meta: string | undefined;
  readonly status: PageHeaderState | undefined;
  readonly rows: readonly InspectorPanelRow[] | undefined;
  readonly notice: InspectorPanelNotice | undefined;
  readonly primary: { readonly label: string; readonly onSelect: () => void; readonly disabledReason: string | undefined; readonly busy: boolean | undefined } | undefined;
  readonly menu: InspectorPanelMenu | undefined;
  readonly onClose: (() => void) | undefined;
};

/** The record the page asked to show, or what is wrong with it. */
export type RecordAsked = { readonly record: AdmittedRecord } | { readonly problem: string };

/** What a reader says when the record is not admitted: caught once, in `askedRecord`. */
class Refused extends Error {}

const refuse = (problem: string): never => {
  throw new Refused(problem);
};

const member = (from: Record<string, unknown>, name: string): unknown => from[name];

const objectOf = (given: unknown, what: string): Record<string, unknown> => (typeof given === 'object' && given !== null && !Array.isArray(given) ? (given as Record<string, unknown>) : refuse(`${what} is not an object`));

/** Text, at most `max` characters as given, through the text gate. */
function text(given: unknown, max: number, what: string): string {
  if (typeof given !== 'string') {
    return refuse(`${what} is not text`);
  }

  return given.length > max ? refuse(`${what} is longer than ${String(max)} characters`) : line(given, max);
}

/** As `text`, and not nothing once it is cleaned. */
function named(given: unknown, max: number, what: string): string {
  const clean = text(given, max, what);
  return clean === '' ? refuse(`${what} is empty`) : clean;
}

/** An identity, which the page's own menu is asked for and which is never drawn: bounded and given back as it came. */
function identity(given: unknown, max: number, what: string): string {
  return typeof given === 'string' && given.length > 0 && given.length <= max ? given : refuse(`${what} is not text of 1 to ${String(max)} characters`);
}

function flag(given: unknown, what: string): boolean {
  return typeof given === 'boolean' ? given : refuse(`${what} is not true or false`);
}

/** `read` of a member that may be left out: `undefined` is out, anything else is read. */
const optional = <T>(given: unknown, read: (value: unknown) => T): T | undefined => (given === undefined ? undefined : read(given));

function rowOf(given: unknown, index: number): InspectorPanelRow {
  const where = `row ${String(index + 1)}`;
  const row = objectOf(given, where);
  const label = named(member(row, 'label'), LIMITS.label, `the label of ${where}`);
  const value = member(row, 'value');
  if (Array.isArray(value)) {
    return value.length > LIMITS.items
      ? refuse(`the list of ${where} has more than ${String(LIMITS.items)} items`)
      : { label, value: value.map((item) => text(item, LIMITS.item, `an item of ${where}`)).filter((item) => item !== '') };
  }

  const copy = optional(member(row, 'copy'), (flagged) => flag(flagged, `copy of ${where}`));
  return { label, value: text(value, LIMITS.value, `the value of ${where}`), mono: optional(member(row, 'mono'), (flagged) => flag(flagged, `mono of ${where}`)), copyLabel: copy === true ? label : undefined };
}

function statusOf(given: unknown): PageHeaderState {
  const status = objectOf(given, 'the status');
  const role = member(status, 'role');
  const label = named(member(status, 'label'), LIMITS.label, 'the label of the status');
  if (typeof role !== 'string' || !Object.hasOwn(ROLES, role)) {
    return refuse('the role of the status is not one of the kit\'s');
  }

  return role === 'progress' ? { label, role, queued: member(status, 'queued') === true } : { label, role: role as Exclude<StatusRole, 'progress'> };
}

function noticeOf(given: unknown): InspectorPanelNotice {
  const notice = objectOf(given, 'the notice');
  const tone = member(notice, 'tone');
  if (tone !== undefined && (typeof tone !== 'string' || !Object.hasOwn(TONES, tone))) {
    return refuse('the tone of the notice is not one of the kit\'s');
  }

  const title = optional(member(notice, 'title'), (given) => text(given, LIMITS.title, 'the title of the notice'));
  return { tone: tone as NoticeTone | undefined, title: title === '' ? undefined : title, message: named(member(notice, 'message'), LIMITS.value, 'the message of the notice') };
}

function primaryOf(given: unknown): NonNullable<AdmittedRecord['primary']> {
  const primary = objectOf(given, 'the primary command');
  const onSelect = member(primary, 'onSelect');
  if (typeof onSelect !== 'function') {
    return refuse('the primary command has no onSelect');
  }

  return {
    label: named(member(primary, 'label'), LIMITS.label, 'the label of the primary command'),
    onSelect: onSelect as () => void,
    disabledReason: optional(member(primary, 'disabled'), (reason) => named(reason, LIMITS.value, 'the reason the primary command is disabled')),
    busy: optional(member(primary, 'busy'), (busy) => flag(busy, 'busy of the primary command')),
  };
}

/**
 * The record `show` was given, admitted: the plain data for the kit's panel, or the first thing that is wrong with it, named. Nothing is drawn for a refusal. A text that is nothing once cleaned is a mistake for the title, a label and a message, and a missing value for a row's value, a meta line and a list's item.
 */
export function askedRecord(given: unknown): RecordAsked {
  try {
    const record = objectOf(given, 'the record');
    const rows = member(record, 'rows');
    if (rows !== undefined && !Array.isArray(rows)) {
      return { problem: 'the rows are not a list' };
    }

    if (rows !== undefined && rows.length > LIMITS.rows) {
      return { problem: `there are more than ${String(LIMITS.rows)} rows` };
    }

    const title = named(member(record, 'title'), LIMITS.title, 'the title');
    const meta = optional(member(record, 'meta'), (given) => text(given, LIMITS.title, 'the meta line'));
    const icon = optional(member(record, 'icon'), (name) => (typeof name === 'string' ? (isIconName(name) ? name : FALLBACK_ICON) : refuse('the icon is not text')));
    const menu = optional(member(record, 'menu'), (value) => {
      const spoken = objectOf(value, 'the menu');
      return { id: identity(member(spoken, 'id'), LIMITS.item, 'the id of the menu'), key: identity(member(spoken, 'key'), LIMITS.key, 'the key of the menu') };
    });
    const onClose = member(record, 'onClose');
    if (onClose !== undefined && typeof onClose !== 'function') {
      return { problem: 'onClose is not a function' };
    }

    return {
      record: {
        title,
        icon,
        meta: meta === '' ? undefined : meta,
        status: optional(member(record, 'status'), statusOf),
        rows: (rows as readonly unknown[] | undefined)?.map(rowOf),
        notice: optional(member(record, 'notice'), noticeOf),
        primary: optional(member(record, 'primary'), primaryOf),
        menu,
        onClose: onClose as (() => void) | undefined,
      },
    };
  } catch (error) {
    if (error instanceof Refused) {
      return { problem: error.message };
    }

    throw error;
  }
}
