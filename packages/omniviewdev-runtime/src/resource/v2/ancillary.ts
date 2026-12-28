
/** Ancillary transport traits; finite support comes only from the qualified catalog. */
export type Feature =
  | 'connections'
  | 'connectionBrowser'
  | 'connectionOverlay'
  | 'scopeValues'
  | 'presentation'
  | 'schemaResolver'
  | 'schemaDocuments'
  | 'relationships'
  | 'health'
  | 'actionCatalog'
  | 'actionPreview'
  | 'streamingActions'
  | 'sourceSessions';
export interface FeatureSet {
  traits: readonly Feature[];
}

