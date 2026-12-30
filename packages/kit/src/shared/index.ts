export type { DataAttributes } from './dataAttributes';
export { closeAfterBlur } from './closeAfterBlur';
export type { ClosesAfterBlur } from './closeAfterBlur';
export { fadeOut } from './fadeOut';
export { focusEntry, focusSearch, requestEntry } from './entry';
export type { IdentityRef } from './identityRef';
export type { VisualRef } from './visualRef';
export {
  MAX_WORDS as TEXT_MATCH_MAX_WORDS,
  PHRASE_BONUS as TEXT_MATCH_PHRASE_BONUS,
  domId as searchDomId,
  exactTitleScore as scoreExactTextMatch,
  highlight as highlightText,
  partsOf as splitMatchedText,
  scoreCandidate as scoreTextMatch,
  wordsOf as searchWords,
} from './textMatch';
export type {
  Fields as TextMatchFields,
  LabelPart as TextMatchPart,
  Range as TextMatchRange,
} from './textMatch';
export { useWidth } from './useMeasure';
export { whenUsedElsewhere, whenWindowLeft } from './usedElsewhere';
