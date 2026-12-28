import type { SlotDeclaration } from './entry';
import type { BindAnswer, ChangeOutcome, Row, UsedBy } from './types';
import { BIND, entryOf, REFUSALS } from './words';

// What the page says of a change of a binding, and which slots and credentials a person may choose for one. A slot takes the types it declares, exactly (`slotAccepts` in the host), and the host serves a credential it can read, so the choices
// are made here from what the plugin declared and what the page holds, and the host checks the same again and has the last word.

/** What a person asked of a slot: to bind it to a credential, or to clear it. */
export type Verb = 'bind' | 'clear';

/** The most characters of a credential's name that an outcome's line carries: the title and the line stay short whatever a person called it, and the list has the name whole. */
const NAME_MAX = 18;

/** A name cut to `NAME_MAX` UTF-16 units (what the page counts a line in), by whole characters: a pair of surrogates is never split. */
const cut = (name: string): string => {
  if (name.length <= NAME_MAX) {
    return name;
  }

  let kept = '';
  for (const letter of name) {
    if (kept.length + letter.length > NAME_MAX - 1) {
      break;
    }

    kept += letter;
  }

  return `${kept}\u2026`;
};

/** What a bind took a slot off, and what it put there: the names of two credentials, as the page knows them. */
export type Replaced = { readonly from: string; readonly to: string };

/** The longest a line of a confirmation may be. */
const LINE_MAX = 80;

/**
 * What a change that the host accepted came to, in a title and one short line, as every state of this page is. The host says what became of the connection by a fixed word; when the restart it was asked for failed it says so by its own error (`restart`: its
 * code), and the binding is saved all the same. A code the page has words for says why in a few words (`REFUSALS`); any other says only that the connection did not start. A connection that stopped before it could restart is a warning: it takes the change when it is started.
 * A bind that took the slot off another credential names both, the one it has now and the one it had: it is a replacement, and the person is told which.
 * `builtIn` says that the plugin has no process: a change that waits for no restart is in use at once.
 */
export function outcomeOf(
  verb: Verb,
  result: BindAnswer['result'],
  stopped: boolean,
  restart: { readonly code: string } | undefined,
  replaced?: Replaced,
  builtIn = false,
): ChangeOutcome {
  const words = BIND.outcome;
  const swap =
    verb === 'bind' && replaced !== undefined
      ? { to: cut(replaced.to), from: cut(replaced.from) }
      : undefined;
  if (restart !== undefined) {
    const why = entryOf(REFUSALS, restart.code)?.label ?? words.failed.line;
    // The words end in a full stop or do not: the names follow a sentence, and a stop is not said twice.
    const named =
      swap === undefined
        ? why
        : words.replaced.failed(why.endsWith('.') ? why.slice(0, -1) : why, swap.to, swap.from);
    return {
      severity: 'warning',
      title: words.failed.title,
      line: named.length <= LINE_MAX ? named : why,
    };
  }

  switch (result) {
    case 'unchanged':
      return { severity: 'info', ...words.unchanged[verb] };
    case 'restarted':
      return swap === undefined
        ? { severity: 'success', ...words.restarted[verb] }
        : {
            severity: 'success',
            title: words.replaced.restarted.title,
            line: words.replaced.restarted.line(swap.to, swap.from),
          };
    case 'next-start':
      if (stopped) {
        return swap === undefined
          ? { severity: 'warning', ...words.stopped[verb] }
          : {
              severity: 'warning',
              title: words.replaced.stopped.title,
              line: words.replaced.stopped.line(swap.to, swap.from),
            };
      }

      const [plainly, replacing] = builtIn
        ? [words.used, words.replaced.used]
        : [words.next, words.replaced.next];
      return swap === undefined
        ? { severity: 'success', ...plainly[verb] }
        : { severity: 'success', title: replacing.title, line: replacing.line(swap.to, swap.from) };
    case 'unknown':
      return { severity: 'info', ...words.saved };
  }
}

/** The slots of a plugin that take a credential of this type, in the order the plugin declares them. */
export const slotsFor = <S extends Pick<SlotDeclaration, 'accepts'>>(
  slots: readonly S[],
  type: string,
): readonly S[] => slots.filter((slot) => slot.accepts.includes(type));

const raw = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/**
 * The credentials of a plugin that a slot takes, by name: the ones the host can read (not a record that is unreadable or damaged, not a binding whose credential is gone) of a type the slot takes. An issued credential is among them, whatever its lease says: a
 * recipe is a credential of the type its issuer makes, and one that needs attention can be bound (it is the person's to fix). The row says where each stands, for the person who chooses.
 */
export function credentialsFor(
  rows: readonly Row[],
  plugin: string,
  slot: Pick<SlotDeclaration, 'name' | 'accepts'>,
): readonly Row[] {
  return rows
    .filter(
      (row) =>
        row.plugin === plugin && row.form === 'credential' && slot.accepts.includes(row.type),
    )
    .sort(
      (a, b) =>
        raw(a.label.toLowerCase(), b.label.toLowerCase()) ||
        raw(a.label, b.label) ||
        raw(a.id, b.id),
    );
}

/** What a slot of a connection is bound to, by the rows the page holds: the row of the credential (or what stands for one that is gone, or that the host cannot read) and the connection's use of it, which says whether its start was refused. */
export type Held = { readonly row: Row; readonly use: UsedBy };

/**
 * What a slot of a plugin's connection is bound to NOW, from the rows the page holds: they are kept current by the host's events, so a sheet that says it says what is there, and not what was there when the sheet was opened. A slot that is bound to nothing, and a
 * connection's damaged record of bindings (which has no slot: ask with an empty one), are what the rows say they are.
 */
export function boundTo(
  rows: readonly Row[],
  plugin: string,
  connection: string,
  slot: string,
): Held | undefined {
  for (const row of rows) {
    if (row.plugin !== plugin) {
      continue;
    }

    const use = row.usedBy.find(
      (candidate) => candidate.connection === connection && candidate.slot === slot,
    );
    if (use !== undefined) {
      return { row, use };
    }
  }

  return undefined;
}

/** What a bind of a slot replaces, in the words said beside its button: the credential by name, and by what it is where it is gone or cannot be read. */
export function replacesWords(row: Row): string {
  switch (row.form) {
    case 'credential':
      return BIND.replaces.credential(row.label);
    case 'missing':
      return BIND.replaces.gone;
    case 'unreadable':
    case 'damaged':
    case 'record':
    case 'problem':
      return BIND.replaces.unreadable;
  }
}
