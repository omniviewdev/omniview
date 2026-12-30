import type { SlotDeclaration } from './entry';
import { NO_WORDS, type Presentation } from './presentation';
import type { ConnectionChoice, Face, FailureWords, Row } from './types';
import { SLOTS } from './words';
import { compareText } from '../../core/values';

// The connection-first view of the facts the credential rows already hold: one row for each slot of each connection, bound or not. What is bound comes from the credential rows' own `usedBy` (a credential, a binding whose credential is gone, one the host cannot read, a
// connection's damaged record of bindings), and what is not bound is every slot a running plugin declares for a connection the window lists that no row says is bound. The window's connection store names a connection and says whether it runs; its key is what the host is
// asked by and is never drawn.

export type SlotRow = {
  /** The row's identity: plugin, connection and slot. The connection's key is in it and is drawn nowhere. */
  readonly key: string;
  readonly plugin: string;
  readonly pluginName: string;
  /** The plugin runs: only then can a slot of its connections be changed. */
  readonly running: boolean;
  /** What the host is asked by: never drawn. */
  readonly connection: string;
  readonly name: string;
  /** The window says the connection runs: only then does a change that applies now restart anything. */
  readonly connected: boolean;
  /** Empty for a connection's damaged record of bindings, which has no slot. */
  readonly slot: string;
  /** What a person calls the slot: its plugin's title for it, else its name; empty for a connection's damaged record, which has none. */
  readonly slotTitle: string;
  /** One line that says what the slot is for, in its plugin's words, or empty. */
  readonly slotNote: string;
  /** The ids of the types the slot takes, where the plugin's declarations are known. */
  readonly accepts: readonly string[];
  /** What those types are called, in the same order. */
  readonly takes: readonly string[];
  /** What is bound: a credential, or the row of a binding whose credential is gone or that the host cannot read; none where nothing is. */
  readonly bound: Row | undefined;
  /** What a person reads of what is bound: the credential's name, or that nothing is. */
  readonly label: string;
  readonly face: Face;
  readonly note: string;
  /** Why the host refused to start the connection on what is bound, in the page's words. */
  readonly refusal: FailureWords | undefined;
  /** Nothing is bound to the slot. */
  readonly needsBinding: boolean;
  /** What is bound is not in good order, or the host refused to start the connection on it. */
  readonly problem: boolean;
};

const NO_TYPES: readonly string[] = [];

/** No slot: what a plugin that has not been read declares. */
export const NO_SLOTS: readonly SlotDeclaration[] = [];

const keyOf = (plugin: string, connection: string, slot: string): string =>
  JSON.stringify([plugin, connection, slot]);

/** The answer of the filter "State": where a slot stands, in one of the three words the filter has. */
export const standingOf = (row: SlotRow): 'needs-binding' | 'problem' | 'ready' =>
  row.needsBinding ? 'needs-binding' : row.problem ? 'problem' : 'ready';

/**
 * Every slot of every connection, in the order the list opens in (by the connection's name as plain text, then plugin, then slot: the first is the one the detail shows until the person chooses another). A plugin that does not run, or that the page could not ask for its declarations, has the rows of what is bound and none for what is not: its slots are not known. A binding of
 * a connection the window does not list is a row all the same, named as the credential's own list names it (`Unlisted connection`), so that it can be seen and cleared.
 */
export function slotRowsOf(
  rows: readonly Row[],
  offering: ReadonlyArray<{ readonly id: string; readonly name: string }>,
  connectionsOf: (plugin: string) => readonly ConnectionChoice[],
  slotsOf: (plugin: string) => readonly SlotDeclaration[],
  words: Presentation = NO_WORDS,
): readonly SlotRow[] {
  const made = new Map<string, SlotRow>();
  for (const row of rows) {
    for (const use of row.usedBy) {
      const key = keyOf(row.plugin, use.connection, use.slot);
      if (made.has(key)) {
        continue;
      }

      const declaredSlot = slotsOf(row.plugin).find((declared) => declared.name === use.slot);
      const accepts = declaredSlot?.accepts ?? NO_TYPES;
      made.set(key, {
        key,
        plugin: row.plugin,
        pluginName: row.pluginName,
        running: row.pluginRunning,
        connection: use.connection,
        name: use.name,
        connected: use.connected,
        slot: use.slot,
        slotTitle: use.slotTitle,
        slotNote: declaredSlot?.description ?? '',
        accepts,
        takes: accepts.map(words.typeTitle),
        bound: row,
        label: row.label,
        face: row.face,
        note: row.note,
        refusal: use.refusal,
        needsBinding: false,
        problem: row.form !== 'credential' || row.attention || use.refusal !== undefined,
      });
    }
  }

  for (const plugin of offering) {
    const choices = connectionsOf(plugin.id);
    for (const slot of slotsOf(plugin.id)) {
      for (const choice of choices) {
        const key = keyOf(plugin.id, choice.key, slot.name);
        if (!made.has(key)) {
          made.set(key, {
            key,
            plugin: plugin.id,
            pluginName: plugin.name,
            running: true,
            connection: choice.key,
            name: choice.name,
            connected: choice.connected,
            slot: slot.name,
            slotTitle: slot.title,
            slotNote: slot.description,
            accepts: slot.accepts,
            takes: slot.accepts.map(words.typeTitle),
            bound: undefined,
            label: SLOTS.none.label,
            face: SLOTS.none.face,
            note: '',
            refusal: undefined,
            needsBinding: true,
            problem: false,
          });
        }
      }
    }
  }

  return [...made.values()].sort(
    (a, b) =>
      compareText(a.name.toLowerCase(), b.name.toLowerCase()) ||
      compareText(a.name, b.name) ||
      compareText(a.pluginName.toLowerCase(), b.pluginName.toLowerCase()) ||
      compareText(a.pluginName, b.pluginName) ||
      compareText(a.slot, b.slot) ||
      compareText(a.key, b.key),
  );
}
