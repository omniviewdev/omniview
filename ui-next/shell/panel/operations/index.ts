// The host's Operations tool: the model that turns the activity feed's tasks into rows (`createOperations`) and the words, glyph and place of the tool. The body that draws the rows (`./OperationsBody`) is not exported
// here: a window loads it when the tool is first drawn. docs/ui-next/status/PT1.md says how they fit together.
export { createOperations } from './model';
export { OPERATIONS_EMPTY, OPERATIONS_TOOL, OPERATIONS_TOOL_ID } from './tool';
export type { CancelFailure, Operation, OperationRetry, OperationState, Operations, OperationsDeps, OperationsSnapshot, ProgressFace } from './types';
