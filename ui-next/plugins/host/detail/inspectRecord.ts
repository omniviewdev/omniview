import {
  isIconName,
  type IconName,
  type IdentityRef,
  type InspectorPanelMenu,
  type InspectorPanelNotice,
  type InspectorPanelProps,
  type InspectorPanelRow,
  type NoticeTone,
  type PageHeaderState,
  type StatusRole,
} from '@omniviewdev/kit';
import { isVisualKey } from '../../../../packages/omniviewdev-runtime/src/ui/contract/visualRef';
import { line } from '../../../shell/core/notices/text';

// What a custom page's quick view is admitted as (LH4c, `CustomPageContextV1.inspector.show`; `InspectRecordV1` says the bounds). The record is plugin data, read as such and never trusted to its type: every text goes through the host's text gate; text that is only read is cut at its bound, and what a cut would
// make a wrong fact (a value that is copied, an identity, a count) is refused; a record that fails anywhere, or cannot be read at all (a getter or a Proxy that throws), is refused whole with the reason, so that a half of one is never drawn. What comes out is plain data for the kit's `InspectorPanel`,
// built here and never the page's own object, and the page's two functions, CONTAINED: one that throws is said (`Caught`) and harms nothing, so the host may call them from an effect or a listener.

/** What the kit's panel is given, and the page's own `onClose`. */
export type AdmittedRecord = {
  readonly panel: Pick<
    InspectorPanelProps,
    'title' | 'icon' | 'meta' | 'status' | 'rows' | 'notice' | 'primary' | 'menu'
  >;
  /** The connection the record is about: its tile stands in place of the icon. */
  readonly identity?: IdentityRef | undefined;
  readonly onClose: (() => void) | undefined;
};

type RecordAsked = { readonly record: AdmittedRecord } | { readonly problem: string };
/** Says that a function of the page's own threw: which, and what it threw. */
type Caught = (what: string, error: unknown) => void;

/** The bounds, in characters as given, and counts. */
const LIMITS = {
  title: 120,
  label: 40,
  value: 512,
  item: 64,
  key: 256,
  rows: 24,
  items: 16,
} as const;

/** The glyph of a record whose `icon` is text that the kit's registry does not name, as for a tab's glyph. */
const FALLBACK_ICON: IconName = 'box';
/** The closed sets, written so that the compiler holds them to the kit's types. */
const ROLES: Readonly<Record<StatusRole, true>> = {
  healthy: true,
  running: true,
  progress: true,
  attention: true,
  error: true,
  stopped: true,
  info: true,
};
const TONES: Readonly<Record<NoticeTone, true>> = {
  info: true,
  success: true,
  warning: true,
  error: true,
};

/** What a reader says when the record is not admitted: caught once, in `askedRecord`. */
class Refused extends Error {}

const refuse = (problem: string): never => {
  throw new Refused(problem);
};

const objectOf = (given: unknown, what: string): Record<string, unknown> =>
  typeof given === 'object' && given !== null && !Array.isArray(given)
    ? (given as Record<string, unknown>)
    : refuse(`${what} is not an object`);

/** Text through the host's text gate, cut at `max` characters with the gate's ellipsis; with `whole` it is refused over `max` instead, for what a cut would make a wrong fact. */
function text(given: unknown, max: number, what: string, whole = false): string {
  if (typeof given !== 'string') {
    return refuse(`${what} is not text`);
  }

  return whole && given.length > max
    ? refuse(`${what} is longer than ${String(max)} characters`)
    : line(given, max);
}

/** As `text`, and not nothing once it is cleaned. */
function named(given: unknown, max: number, what: string): string {
  const clean = text(given, max, what);
  return clean === '' ? refuse(`${what} is empty`) : clean;
}

/** An identity, which the page's own menu is asked for and which is never drawn: bounded and given back as it came. */
function identity(given: unknown, max: number, what: string): string {
  return typeof given === 'string' && given.length > 0 && given.length <= max
    ? given
    : refuse(`${what} is not text of 1 to ${String(max)} characters`);
}

function flag(given: unknown, what: string): boolean {
  return typeof given === 'boolean' ? given : refuse(`${what} is not true or false`);
}

/** `read` of a member that may be left out: `undefined` is out, anything else is read. */
const optional = <T>(given: unknown, read: (value: unknown) => T): T | undefined =>
  given === undefined ? undefined : read(given);

/** A function of the page's own, made safe to call from an effect or a listener: one that throws is said, and nothing else is harmed. */
const contained = (call: () => void, what: string, caught: Caught) => (): void => {
  try {
    call();
  } catch (error) {
    caught(what, error);
  }
};

function rowOf(given: unknown, index: number): InspectorPanelRow {
  const where = `row ${String(index + 1)}`;
  const row = objectOf(given, where);
  const label = named(row.label, LIMITS.label, `the label of ${where}`);
  const { value } = row;
  if (Array.isArray(value)) {
    return value.length > LIMITS.items
      ? refuse(`the list of ${where} has more than ${String(LIMITS.items)} items`)
      : {
          label,
          value: Array.from(value, (item) => text(item, LIMITS.item, `an item of ${where}`)).filter(
            (item) => item !== '',
          ),
        };
  }

  const copy = optional(row.copy, (flagged) => flag(flagged, `copy of ${where}`)) === true;
  return {
    label,
    value: text(value, LIMITS.value, `the value of ${where}`, copy),
    code: optional(row.code, (flagged) => flag(flagged, `code of ${where}`)),
    copyLabel: copy ? label : undefined,
  };
}

function statusOf(given: unknown): PageHeaderState {
  const status = objectOf(given, 'the status');
  const { role } = status;
  const label = named(status.label, LIMITS.label, 'the label of the status');
  if (typeof role !== 'string' || !Object.hasOwn(ROLES, role)) {
    return refuse("the role of the status is not one of the kit's");
  }

  if (role !== 'progress') {
    return { label, role: role as Exclude<StatusRole, 'progress'> };
  }

  const { motion } = status;
  if (motion !== undefined && motion !== 'auto' && motion !== 'still') {
    return refuse("the motion of the status is not one of the kit's");
  }

  return { label, role, queued: status.queued === true, motion };
}

function noticeOf(given: unknown): InspectorPanelNotice {
  const notice = objectOf(given, 'the notice');
  const { tone } = notice;
  if (tone !== undefined && (typeof tone !== 'string' || !Object.hasOwn(TONES, tone))) {
    return refuse("the tone of the notice is not one of the kit's");
  }

  return {
    tone: tone as NoticeTone | undefined,
    title: optional(notice.title, (title) => text(title, LIMITS.title, 'the title of the notice')),
    message: named(notice.message, LIMITS.value, 'the message of the notice'),
  };
}

function primaryOf(given: unknown, caught: Caught): NonNullable<InspectorPanelProps['primary']> {
  const primary = objectOf(given, 'the primary command');
  const { onSelect } = primary;
  if (typeof onSelect !== 'function') {
    return refuse('the primary command has no onSelect');
  }

  return {
    label: named(primary.label, LIMITS.label, 'the label of the primary command'),
    onSelect: contained(onSelect as () => void, 'primary.onSelect', caught),
    disabledReason: optional(primary.disabled, (reason) =>
      named(reason, LIMITS.value, 'the reason the primary command is disabled'),
    ),
    busy: optional(primary.busy, (busy) => flag(busy, 'busy of the primary command')),
  };
}

/** What stands for a connection: its key in the window's visual store, which holds the host's own record of it, and its name. */
function identityOf(given: unknown): IdentityRef {
  const { visual, name } = objectOf(given, 'the identity');
  return isVisualKey(visual)
    ? { visual, name: named(name, LIMITS.title, 'the name of the identity') }
    : refuse('the identity has no key of the visual store');
}

function menuOf(given: unknown): InspectorPanelMenu {
  const menu = objectOf(given, 'the menu');
  return {
    id: identity(menu.id, LIMITS.item, 'the id of the menu'),
    key: identity(menu.key, LIMITS.key, 'the key of the menu'),
  };
}

/**
 * The record `show` was given, admitted: the plain data for the kit's panel, or the first thing that is wrong with it, named (`the record could not be read` for one that throws as it is read). Nothing is drawn for a refusal. A text that is nothing once cleaned is a mistake for the title, a label and a message, and a missing value for a row's value, a meta line and a list's item.
 */
export function askedRecord(given: unknown, caught: Caught): RecordAsked {
  try {
    const record = objectOf(given, 'the record');
    return {
      record: {
        panel: {
          title: named(record.title, LIMITS.title, 'the title'),
          icon: optional(record.icon, (name) =>
            typeof name === 'string'
              ? isIconName(name)
                ? name
                : FALLBACK_ICON
              : refuse('the icon is not text'),
          ),
          meta: optional(record.meta, (meta) => text(meta, LIMITS.title, 'the meta line')),
          status: optional(record.status, statusOf),
          rows: optional(record.rows, (rows) =>
            !Array.isArray(rows)
              ? refuse('the rows are not a list')
              : rows.length > LIMITS.rows
                ? refuse(`there are more than ${String(LIMITS.rows)} rows`)
                : Array.from(rows, rowOf),
          ),
          notice: optional(record.notice, noticeOf),
          primary: optional(record.primary, (primary) => primaryOf(primary, caught)),
          menu: optional(record.menu, menuOf),
        },
        identity: optional(record.identity, identityOf),
        onClose: optional(record.onClose, (close) =>
          typeof close === 'function'
            ? contained(close as () => void, 'onClose', caught)
            : refuse('onClose is not a function'),
        ),
      },
    };
  } catch (error) {
    return { problem: error instanceof Refused ? error.message : 'the record could not be read' };
  }
}
