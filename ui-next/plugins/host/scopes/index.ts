export { productionReader, productionWatcher } from './api';
export { faceText, FACE_LIMIT } from './face';
export { loadScopes, restoreScopes, SCOPES_SLOT } from './persist';
export type {
  AttachOptions,
  LoadedScopes,
  LoadOptions,
  RestoredScopes,
  ScopesStorage,
} from './persist';
export { ALL_OPTION, NOT_FOUND, pickerOf } from './picker';
export type { ScopePickerInput } from './picker';
export { createScopeSelection, MAX_CHOICES, MAX_VALUES, SCOPES_VERSION } from './selection';
export type { SavedChoice, ScopeSelectionStore, ScopesDocument } from './selection';
export { createScopeValues } from './values';
export type {
  ScopeValuesReader,
  ScopeValuesState,
  ScopeValuesStore,
  ScopeValuesWatcher,
} from './values';

import type { ScopeSelectionStore } from './selection';
import type { ScopeValuesStore } from './values';

/** What the window has to know and do about the scope a person chose: the choice (what each connection is narrowed to) and the values (what a picker offers). Built by the window's wiring. */
export type HostScopes = {
  readonly selection: ScopeSelectionStore;
  readonly values: ScopeValuesStore;
};
