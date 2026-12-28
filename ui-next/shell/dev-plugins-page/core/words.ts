import type { Action, Face, Phase } from './types';

// The words of the Dev plugins page (the mock's `dev-plugins` view, shell-page-devtools.js 848-886): what the page and its cards are called, the word and the glyph of each state, and the verb and glyph of each action. The host says WHICH state, WHICH stage and WHICH action;
// these tables only say them in the page's words. A word the host has none promised for is shown as it came, and a state it has no role for as `Unknown`.

export const PAGE = Object.freeze({
  /** The id of the page in a route: `{ plugin: 'host', contribution: 'dev-plugins' }`. */
  id: 'dev-plugins',
  title: 'Dev plugins',
  /** The tab's glyph: the mock's hammer, which the kit has no glyph for; its wrench is the nearest. */
  icon: 'wrench',
  /** The name of the page's scroll region. */
  region: 'Dev plugins content',
  /** The first read is under way. */
  loading: 'dev plugins',
  /** What the page says when nothing is linked, in the mock's words (shell-page-devtools.js 883). */
  empty: Object.freeze({
    title: 'No plugin is linked for development',
    hint: 'Link a plugin from its folder with omniview dev. Its dev server and its builds appear here.',
  }),
  /** What the page says when the first read failed: nothing is known of the plugins. */
  failed: 'Couldn\u2019t read the dev plugins',
} as const);

/** The state of a plugin as a person reads it: the role of its glyph and the word. A plugin that is starting or building is progress, and one that is stopped is nothing wrong. */
export const PHASES: Readonly<Record<Phase, Face>> = Object.freeze({
  ready: { role: 'healthy', word: 'Ready' },
  starting: { role: 'progress', word: 'Starting' },
  building: { role: 'progress', word: 'Building' },
  failed: { role: 'error', word: 'Failed' },
  stopped: { role: 'stopped', word: 'Stopped' },
  unknown: { role: 'stopped', word: 'Unknown' },
});

/** The parts of a development lifecycle, in the page's words: a stage the host names that is not here is drawn by its own name. */
export const STAGE_WORDS: Readonly<Record<string, string>> = Object.freeze({
  build: 'Build',
  ui: 'Interface',
  backend: 'Backend',
  controllers: 'Controllers',
});

/** How a stage stands, in the host's own states (`devserver.LifecycleStage`): a stage that is pending waits, and one that does not apply is nothing wrong. */
export const STAGE_STATES: Readonly<Record<string, Face>> = Object.freeze({
  pending: { role: 'progress', word: 'Pending', queued: true },
  building: { role: 'progress', word: 'Building' },
  ready: { role: 'healthy', word: 'Ready' },
  error: { role: 'error', word: 'Failed' },
  stopped: { role: 'stopped', word: 'Stopped' },
  'n/a': { role: 'stopped', word: 'Not needed' },
});

/** The face of a stage's state: the host's word when it promised it, else the state as it came and a neutral glyph. */
export const stageFace = (state: string): Face =>
  STAGE_STATES[state] ?? { role: 'stopped', word: state === '' ? 'Unknown' : state };

/** The name of a stage: the page's word for it, else the host's own. */
export const stageName = (name: string): string => STAGE_WORDS[name] ?? name;

/** The verb and the glyph of each action. The glyphs are the kit's: it has no hammer and no stop square, so Rebuild is the wrench and Stop is the power glyph the Plugins page's Disable is. */
export const ACTION_WORDS: Readonly<
  Record<
    Action,
    {
      readonly label: string;
      readonly icon: 'play' | 'power-off' | 'rotate-cw' | 'wrench' | 'refresh';
    }
  >
> = Object.freeze({
  start: { label: 'Start', icon: 'play' },
  stop: { label: 'Stop', icon: 'power-off' },
  restart: { label: 'Restart', icon: 'rotate-cw' },
  rebuild: { label: 'Rebuild', icon: 'wrench' },
  reload: { label: 'Reload', icon: 'refresh' },
});

/** The labels of a card's facts. */
export const FACTS = Object.freeze({
  source: 'Source',
  devServer: 'Dev server',
  lastBuild: 'Last build',
  stages: 'Stages',
});

/** What a fact the host has no value for says (the kit's missing-value dash is named by it). */
export const NO_BUILD = 'No build yet';

/** The words of a card's sections. */
export const SECTIONS = Object.freeze({ problems: 'Problems', output: 'Output' });

/** `1 error`, `2 warnings`: a count and its noun. */
export const counted = (count: number, one: string, other: string): string =>
  `${count.toLocaleString('en-US')} ${count === 1 ? one : other}`;

/** What the problems of a plugin come to, in a line: `2 errors, 1 warning`. */
export function problemsSummary(errors: number, warnings: number): string {
  const parts = [
    errors > 0 ? counted(errors, 'error', 'errors') : '',
    warnings > 0 ? counted(warnings, 'warning', 'warnings') : '',
  ].filter((part) => part !== '');
  return parts.join(', ');
}

/** How long a build took, in the units a person reads: `640 ms`, `3.1 s`, `1 min 12 s`. */
export function durationOf(ms: number): string {
  if (ms < 1000) {
    return `${Math.round(ms)} ms`;
  }

  if (ms < 60_000) {
    return `${(ms / 1000).toFixed(1)} s`;
  }

  const seconds = Math.round(ms / 1000);
  return `${Math.floor(seconds / 60)} min ${seconds % 60} s`;
}

/** What the output says when its stream is over because the plugin is not running. */
export const OUTPUT_LABEL = (name: string): string => `${name} output`;

/** The tools the host's problems come from, in the words a row shows them: the host names them by the tool, and a tool it has no word for is shown as it came. */
export const TOOL_WORDS: Readonly<Record<string, string>> = Object.freeze({
  'go-build': 'Go build',
  vite: 'Vite',
  theme: 'Theme',
});
export const toolWord = (tool: string): string => TOOL_WORDS[tool] ?? tool;

/** The label of the list of a plugin's problems. */
export const PROBLEMS_LABEL = (name: string): string => `Problems of ${name}`;

/** What a card says under its problems when the host holds more than the page keeps. */
export const omittedWords = (omitted: number): string =>
  `and ${counted(omitted, 'more', 'more')} not shown`;

/** What an action the window asked for says while it runs: the host's own `busy` says it for every window, this is the sentence of a request that has not been answered. */
export const ASKED: Readonly<Record<Action, string>> = Object.freeze({
  start: 'Starting\u2026',
  stop: 'Stopping\u2026',
  restart: 'Restarting\u2026',
  rebuild: 'Rebuilding\u2026',
  reload: 'Reloading\u2026',
});

/** What a failed action says when the host gave no sentence of its own. */
export const ACTION_FAILED = (action: Action, name: string): string =>
  `Couldn\u2019t ${action} ${name}.`;
