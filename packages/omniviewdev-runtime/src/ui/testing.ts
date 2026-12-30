// The helpers of a plugin's tests (`@omniviewdev/runtime/ui/testing`): what the host checks of a bundle before it builds anything from it (its contribution, and the cells it hands over as data), the guard that a surface carries no sentence, the labels of a contribution that are too long, and the body of a record as the host tells it.
// A test imports this entry and no bundle does. The entry imports the root of the kit, and the kit's root imports React, so loading it loads React; no file of the entry reads the router or a host module.
export { admit, CONTRIBUTION_EXPORT_V1, openable } from './contract/admit.js';
export type { Admission } from './contract/admit.js';
export { admitCell, CELL_LIMITS, CELL_VOCABULARY } from './contract/cell.js';
export type { CellRefusal } from './contract/cell.js';
export {
  expectNoProse,
  MAX_NOTICE_WORDS,
  MAX_TIP_WORDS,
  MAX_WORDS,
  proseOf,
  tipProse,
  watchTips,
  wordsOf,
  wordyLabels,
} from './contract/prose.js';
export type { Prose, ProseOptions, TipWatch, WordyLabel } from './contract/prose.js';
export { tellBody } from '../resource/v2/tellBody.js';
// The stand-in for the graph handle of a page (`ContextV1.graph`): a test builds one and gives its `host` to the page's context.
export { createGraphDouble } from './graphDouble';
export type { GraphDouble, GraphDoubleRead, GraphOperation, GraphOperations } from './graphDouble';
// A contributed view in a test, drawn with the object of its page, rows, links and states, as strictly as the host answers: a record holds what was asked for, and a read the test did not describe throws.
export { createViewDouble } from '../viewdata/viewDouble';
export type {
  DoubledAnswer,
  DoubledObject,
  DoubledState,
  ViewAnswers,
  ViewDouble,
} from '../viewdata/viewDouble';
