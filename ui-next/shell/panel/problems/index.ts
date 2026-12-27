// The host's Problems tool (ch16 S74, S121): the tool's place, glyph and words, and what its list says. The body (`./ProblemsBody`) is not exported here: a window loads it when the tool is first drawn.
// docs/ui-next/status/PT1.md says how they fit together; the list is the host's registry, which the window reads (`plugins/host/problems`).
export { badgeOf, NOTHING, sameFixes, UNSEARCHED } from './model';
export { PROBLEMS_EMPTY, PROBLEMS_TOOL, PROBLEMS_TOOL_ID } from './tool';
export type { Condition, FacetCount, FindingRef, Fixes, Problems, ProblemsSnapshot, Severity } from './types';
