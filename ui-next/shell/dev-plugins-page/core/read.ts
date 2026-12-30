import { BOUNDS, countOf, instantOf, lineOf, MAX_FACTS, MAX_PROBLEMS, plain } from './text';
import type {
  Action,
  ActionFact,
  Build,
  LogLine,
  LogPage,
  Phase,
  Plugin,
  Problem,
  Snapshot,
  Stage,
} from './types';

// What the page keeps of what the service answers. Each reader takes the members it names and no others, and builds a new object from them: whatever else an answer carries (a member of a newer host, one that a defect put there) is not copied, so it cannot
// reach a screen or a snapshot. Text is bounded and cleaned here (`text.ts`), before it enters the store; a word of the host's is one of the words it promised, or `unknown`; a list Go sent as `null` is empty.

type Loose = Readonly<Record<string, unknown>>;

const NOTHING: Loose = Object.freeze({});

/** The members of a value that is an object, and none for anything else. */
const looseOf = (value: unknown): Loose =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Loose) : NOTHING;

/** The items of a list; a list Go sent as `null`, or anything that is not a list, is empty. */
const listOf = (value: unknown): readonly unknown[] =>
  Array.isArray(value) ? (value as readonly unknown[]) : [];

const PHASES: readonly Phase[] = ['ready', 'starting', 'building', 'failed', 'stopped'];
export const ACTIONS: readonly Action[] = ['start', 'stop', 'restart', 'rebuild', 'reload'];

const phaseOf = (value: unknown): Phase => PHASES.find((phase) => phase === value) ?? 'unknown';
const actionOf = (value: unknown): Action | undefined => ACTIONS.find((action) => action === value);

/** An id is matched against the window's own and sent back to the host: it is kept as it came when it is text of a sane length, and is nothing otherwise. */
const idOf = (value: unknown): string =>
  typeof value === 'string' && value.length > 0 && value.length <= BOUNDS.id ? value : '';

function stageOf(wire: unknown): Stage | undefined {
  const stage = looseOf(wire);
  const name = plain(stage.name, BOUNDS.stage);
  return name === '' ? undefined : { name, state: plain(stage.state, BOUNDS.stage) };
}

function problemOf(wire: unknown): Problem | undefined {
  const problem = looseOf(wire);
  const message = plain(problem.message, BOUNDS.message);
  if (message === '') {
    return undefined;
  }

  return {
    source: plain(problem.source, BOUNDS.tool),
    severity: problem.severity === 'warning' ? 'warning' : 'error',
    location: plain(problem.location, BOUNDS.location),
    message,
  };
}

function actionFactOf(wire: unknown): ActionFact | undefined {
  const fact = looseOf(wire);
  const action = actionOf(fact.action);
  if (action === undefined) {
    return undefined;
  }

  const reason = plain(fact.disabled, BOUNDS.sentence);
  return { action, disabled: reason === '' ? undefined : reason };
}

function buildOf(wire: unknown): Build | undefined {
  const build = looseOf(wire);
  const at = instantOf(build.at);
  return at === undefined ? undefined : { at, durationMs: countOf(build.durationMs) };
}

const present = <T>(item: T | undefined): item is T => item !== undefined;

/** One development plugin. A record with no id is nothing: there is no plugin to name. */
export function pluginOf(wire: unknown): Plugin | undefined {
  const plugin = looseOf(wire);
  const id = idOf(plugin.id);
  if (id === '') {
    return undefined;
  }

  const name = plain(plugin.name, BOUNDS.name);
  const busy = actionOf(plugin.busy);
  const devServer = plain(plugin.devServer, BOUNDS.address);
  const error = plain(plugin.error, BOUNDS.sentence);
  return {
    id,
    name: name === '' ? id : name,
    version: plain(plugin.version, BOUNDS.version),
    source: plain(plugin.source, BOUNDS.path),
    phase: phaseOf(plugin.phase),
    busy,
    ui: plugin.ui === true,
    backend: plugin.backend === true,
    devServer: devServer === '' ? undefined : devServer,
    generation: idOf(plugin.generation),
    stages: listOf(plugin.stages).slice(0, MAX_FACTS).map(stageOf).filter(present),
    lastBuild: buildOf(plugin.lastBuild),
    error: error === '' ? undefined : error,
    problems: listOf(plugin.problems).slice(0, MAX_PROBLEMS).map(problemOf).filter(present),
    errors: countOf(plugin.errors),
    warnings: countOf(plugin.warnings),
    actions: listOf(plugin.actions).slice(0, MAX_FACTS).map(actionFactOf).filter(present),
  };
}

/** The host's snapshot: every development plugin, once each by id (the first of a repeated id), in the order the host sent them. */
export function snapshotOf(wire: unknown): Snapshot {
  const snapshot = looseOf(wire);
  const seen = new Set<string>();
  const plugins: Plugin[] = [];
  for (const item of listOf(snapshot.plugins)) {
    const plugin = pluginOf(item);
    if (plugin !== undefined && !seen.has(plugin.id)) {
      seen.add(plugin.id);
      plugins.push(plugin);
    }
  }

  return {
    revision: countOf(snapshot.revision),
    plugins,
    worst: plugins.length === 0 ? undefined : phaseOf(snapshot.worst),
  };
}

const LEVELS = ['debug', 'info', 'warn', 'error'] as const;

/** One line of output, or nothing for a record that has no number: the cursor is what a reader continues after. */
export function lineOfEntry(wire: unknown): LogLine | undefined {
  const entry = looseOf(wire);
  const seq = countOf(entry.seq, 0);
  if (seq === 0) {
    return undefined;
  }

  return {
    seq,
    timestamp: typeof entry.timestamp === 'string' ? entry.timestamp : '',
    level: LEVELS.find((level) => level === entry.level),
    text: lineOf(entry.message),
  };
}

/** A page of output: its lines in the order the host sent them (which is the order they were written in), and the cursor after them. */
export function logPageOf(wire: unknown): LogPage {
  const page = looseOf(wire);
  return {
    lines: listOf(page.entries).map(lineOfEntry).filter(present),
    next: countOf(page.next),
    more: page.more === true,
  };
}

/** The lines of one plugin in a batch of the output event, which carries those of every plugin: the host's event is an array of entries, each naming its plugin. */
export function linesOfBatch(wire: unknown, plugin: string): readonly LogLine[] {
  const lines: LogLine[] = [];
  for (const item of listOf(wire)) {
    if (looseOf(item).pluginID === plugin) {
      const line = lineOfEntry(item);
      if (line !== undefined) {
        lines.push(line);
      }
    }
  }

  return lines;
}

/** The plugins a batch of the output event has lines of, in the order they first appear: what a dispatcher reads once per batch. */
export function pluginsOfBatch(wire: unknown): readonly string[] {
  const seen = new Set<string>();
  for (const item of listOf(wire)) {
    const id = idOf(looseOf(item).pluginID);
    if (id !== '') {
      seen.add(id);
    }
  }

  return [...seen];
}
