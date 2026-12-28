// Handwritten projection of backend/pkg/resourcecatalog navigation/overlay DTOs
// and backend/pkg/plugin/resource/schema_service.go. Catalog DTO fields carry no
// JSON tags, so their wire names are the Go field names.
import type { Operation, SchemaTarget, Value } from './domain';

export type PathSegmentKind = 'field' | 'mapValue' | 'item';
export interface PathSegment {
  Kind: PathSegmentKind;
  Name?: string;
}
export interface BranchCondition {
  Pointer: string;
  Branch: number;
  Combinator: 'anyOf' | 'oneOf';
}
export type SchemaFieldType =
  | 'null'
  | 'boolean'
  | 'string'
  | 'integer'
  | 'number'
  | 'object'
  | 'array';
export interface FieldInfo {
  Segment: PathSegment;
  /** Empty means any. */
  Types: readonly SchemaFieldType[] | null;
  Format: string;
  Title: string;
  Description: string;
  Enum: readonly Value[] | null;
  Presence: 'required' | 'optional' | 'unknown';
  Nullable: 'yes' | 'no' | 'unknown';
  Applicability: 'unconditional' | 'conditional';
  Conditions: readonly BranchCondition[] | null;
  CELChecking: 'static' | 'partial' | 'dynamic';
  HasChildren: boolean;
  /** Always "unsupported": a schema never grants native filtering. */
  NativeFilter: 'unsupported';
}
export interface SchemaConstraint {
  Pointer: string;
  Keyword: string;
}
export type HostEvaluation = 'schemaChecked' | 'dynamic' | 'unavailable' | 'unsupported';
export interface TypeOverlay {
  Operations: readonly Operation[];
  NativeQueryLanguages: readonly string[];
  HostEvaluation: HostEvaluation;
  /** Error code when HostEvaluation is unavailable or unsupported. */
  HostEvaluationCode: string;
  Validation: 'full' | 'reduced' | 'none';
  Unvalidated: readonly SchemaConstraint[] | null;
}
export type EditorSchemaStatus =
  | 'available'
  | 'absent'
  | 'unavailable'
  | 'unsupported'
  | 'invalid'
  | 'limit';
export interface EditorSchemaResult {
  type: string;
  target: SchemaTarget;
  observation: string;
  schemaRevision?: string;
  dialect?: string;
  root?: string;
  status: EditorSchemaStatus;
  code?: string;
  document?: EditorSchemaDocument;
}
/** Host-rendered draft-07 editor document. */
export interface EditorSchemaDocument {
  documentId: string;
  schema: unknown;
}

/**
 * What the host tells of the schema that a `schema` binding names (`viewdata.SchemaPayload`). A binding with no path asks for the whole type: the answer carries `root` and `document`, the editor's draft-07 document rooted at
 * `root`. A binding with a path asks for one field: the answer carries `field` (what the catalog lists of it among the fields of its parent; none for the root), the `fields` one tier below it, what the host can check of the
 * type (`overlay`), and whether the list was cut short. `status` says what the catalog found, and the binding's `DataState` says how far to trust it.
 */
export interface SchemaAnswer {
  type: string;
  target: SchemaTarget;
  /** Names this read of the schema: two reads that find the same schema in the same state have the same observation. */
  observation: string;
  status: EditorSchemaStatus;
  /** The reviewed machine code of a status that is not `available`. */
  code?: string;
  schemaRevision?: string;
  dialect?: string;
  root?: string;
  document?: EditorSchemaDocument;
  field?: FieldInfo;
  fields?: readonly FieldInfo[];
  overlay?: TypeOverlay;
  truncated?: boolean;
  truncationReason?: string;
}
