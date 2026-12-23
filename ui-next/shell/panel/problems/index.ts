// The host's Problems tool (ch16 S74, S121): the body that draws the problems of now (`ProblemsBody`) and the tool's place, glyph and words. docs/ui-next/status/PT1.md
// says how they fit together; the list is the host's registry, which the window reads (`plugins/host/problems`).
export { badgeOf, NOTHING, sameFixes } from './model';
export { ProblemsBody } from './ProblemsBody';
export { PROBLEMS_EMPTY, PROBLEMS_TOOL, PROBLEMS_TOOL_ID } from './tool';
export type { Condition, FacetCount, Fixes, Problems, ProblemsSnapshot, Severity } from './types';
