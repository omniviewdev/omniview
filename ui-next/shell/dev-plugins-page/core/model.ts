import type { Action, Face, Plugin, Snapshot } from './types';
import { ACTION_WORDS, PHASES, problemsSummary, stageFace, stageName, toolWord } from './words';

// What a card draws, made from the host's descriptor of a plugin and nothing else: the page decides none of it. Which stages a plugin has, which actions it offers and in what order, why one cannot run, what failed and which problems it left are the host's
// (`backend/pkg/plugin/devtools`); this file puts each in the page's words and glyphs.

/** One stage of the lifecycle: its name and how it stands. */
export type StageFact = { readonly name: string; readonly face: Face };

/** One command of a card: the host's action with its verb and glyph, why it cannot run, and whether the host is running it now. */
export type CardAction = {
  readonly action: Action;
  readonly label: string;
  readonly icon: (typeof ACTION_WORDS)[Action]['icon'];
  readonly disabled: string | undefined;
  readonly busy: boolean;
};

/** A problem as the list draws it: the tool, the place and the words, and a key that names it among the others. */
export type ProblemRow = {
  readonly id: string;
  readonly severity: 'error' | 'warning';
  readonly message: string;
  readonly location: string | undefined;
  readonly source: string | undefined;
};

export type Card = {
  readonly status: Face;
  readonly stages: readonly StageFact[];
  readonly actions: readonly CardAction[];
  readonly problems: readonly ProblemRow[];
  /** `2 errors, 1 warning`: what the problems come to, from the host's counts. Empty with none. */
  readonly summary: string;
  /** How many problems the host holds that the page does not keep. */
  readonly omitted: number;
};

/** The face of a plugin's phase. */
export const statusOf = (plugin: Plugin): Face => PHASES[plugin.phase];

/** The state of the page's header: the worst phase among the plugins, as the chip of its card says it, with no count. Absent with no plugin. */
export const headerState = (snapshot: Snapshot): Face | undefined =>
  snapshot.worst === undefined ? undefined : PHASES[snapshot.worst];

/**
 * The commands of a card, in the order the host lists them: the one to do first leads. An action the host is running is `busy`, and every other action of that plugin says why it waits (the host's own reason, `disabled`): the page adds no rule of its
 * own. None is filled: a surface has one filled command, and a page of cards has none.
 */
function actionsOf(plugin: Plugin, asked: Action | undefined): readonly CardAction[] {
  return plugin.actions.map(({ action, disabled }) => ({
    action,
    label: ACTION_WORDS[action].label,
    icon: ACTION_WORDS[action].icon,
    disabled,
    busy: plugin.busy === action || asked === action,
  }));
}

/**
 * The rows of a plugin's problems, in the order the host sent them. A key names a problem by what it says and where, with the number of the earlier problems that say the same, so that a problem that is still there keeps its row
 * when the list is read again after a build, and two that are alike are two rows.
 */
export function problemRows(plugin: Plugin): readonly ProblemRow[] {
  const seen = new Map<string, number>();
  return plugin.problems.map((problem) => {
    const base = `${problem.source}\u0000${problem.severity}\u0000${problem.location}\u0000${problem.message}`;
    const nth = seen.get(base) ?? 0;
    seen.set(base, nth + 1);
    return {
      id: nth === 0 ? base : `${base}\u0000${String(nth)}`,
      severity: problem.severity,
      message: problem.message,
      location: problem.location === '' ? undefined : problem.location,
      source: problem.source === '' ? undefined : toolWord(problem.source),
    };
  });
}

/** What a card draws for a plugin, and `asked`, the action this window asked for and has not been answered. */
export function cardOf(plugin: Plugin, asked: Action | undefined): Card {
  const rows = problemRows(plugin);
  return {
    status: statusOf(plugin),
    stages: plugin.stages.map(({ name, state }) => ({
      name: stageName(name),
      face: stageFace(state),
    })),
    actions: actionsOf(plugin, asked),
    problems: rows,
    summary: problemsSummary(plugin.errors, plugin.warnings),
    omitted: Math.max(0, plugin.errors + plugin.warnings - rows.length),
  };
}
