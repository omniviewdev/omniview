// Handwritten projection of plugin-sdk/pkg/resource/v2/domain.go.
// Generated bindings are transport details, not public resource domain types.
import type { ActionDescriptor, ActionScalar, Schema } from '../../action/types';
import type { AccessRoute, ResourceReference } from './reference';

export type { AccessRoute, ResourceAddress, ResourceReference, ScopeEntry } from './reference';
export type ScopeConstraint =
  | { dimension: string; match: 'any' }
  | { dimension: string; match: 'oneOf'; values: readonly string[] };
export type QueryScope = readonly ScopeConstraint[];

/** Exact scalar intent survives transport. Integers never pass through JS number. */
export type Value =
  | ActionScalar
  | { kind: 'timestamp'; value: string }
  | { kind: 'list'; value: readonly Value[] }
  | { kind: 'map'; value: { readonly [key: string]: Value } };

export interface SchemaBinding {
  state: string;
  /** Only for unavailable state: known SDK error code, at most 64 ASCII uppercase/underscore bytes. Never a backend message. */
  unavailableReason?: string;
  revision?: string;
  dialect?: string;
  root?: string;
  documentRef?: SchemaDocumentReference;
  document?: unknown;
}
export interface SchemaDocumentReference { id: string; revision: string }
export interface SchemaDocument { reference: SchemaDocumentReference; dialect: string; document: unknown }
export interface Representation { id: string; revision: string }
export interface AuxiliarySchemaTarget { key: string; reference: ResourceReference; sourceRevision?: string }
export type SchemaTarget =
  | { representation: Representation; auxiliary?: never }
  | { representation?: never; auxiliary: AuxiliarySchemaTarget };
export interface SchemaRequest { route: AccessRoute; type: string; target: SchemaTarget }
export interface SchemaDocumentRequest { request: SchemaRequest; reference: SchemaDocumentReference }
export interface Dimension {
  name: string;
  allowEmpty: boolean;
  /** On a query dimension: its values select one object by its ID, so one object of the type can be read without reading its collection. */
  selectsId?: boolean;
}
// "sourceUpdates" describes source sessions; "mutationUpdate" is a native write.
export type Operation = 'enumerate' | 'get' | 'nativeQuery' | 'sourceUpdates' | 'create' | 'mutationUpdate' | 'delete' | 'action';
export interface ResourceCapability {
  operation: Operation;
  scope: QueryScope;
  guarantee?: string;
  /** On `'mutationUpdate'`: the plugin takes a write as changes to the fields a person changed, not as the whole object. */
  patch?: boolean;
}
/** A step from a record's body to a member of it, any item of a list, or any member of a map. */
export interface WriteOnlyStep {
  Kind: 'field' | 'mapValue' | 'item';
  Name?: string;
  /** On a `'mapValue'`: the members the schema names, which the step does not take. */
  Except?: readonly string[];
}
/**
 * Where the write-only values of a type's records are, as the type's schema marks them. It is what the host's screens do
 * not draw, not an access boundary: a record holds what it held.
 */
export interface WriteOnlyValues {
  /** The places cannot all be listed: no value of a record is to be drawn. */
  everything?: boolean;
  paths?: readonly (readonly WriteOnlyStep[])[];
}
/** Native query schema metadata for display. The host validates queries against exact bounds. */
export interface NativeQueryDescriptor { language: string; description?: string; inputSchema: Schema<number> }
export interface ResourceType {
  type: string;
  displayName: string;
  identityDimensions: readonly Dimension[];
  queryDimensions: readonly Dimension[];
  representations: readonly Representation[];
  defaultRepresentation?: string;
  modelRepresentation?: string;
  nativeQueries?: readonly NativeQueryDescriptor[];
  capabilities: readonly ResourceCapability[];
  acquireOnConnect?: boolean;
  nativeAuthorityHint?: NativeAuthorityHint;
  /** How the type's list and detail read, as data the plugin declared and the host admitted. */
  presentation?: TypePresentation;
  /** Added by the host. Missing while it cannot yet say: it has not read the type's schema, or could not. */
  writeOnly?: WriteOnlyValues;
  /** What the plugin declared of the type's history. `sensitive`: the values of its objects are not to be recorded or shown where the host draws them on its own. */
  history?: { readonly sensitive?: boolean };
  /** The type is a container of separate things that people put there, which deleting one deletes with it: a person types a name before such a delete. */
  deletesContents?: boolean;
}
/** Plain keys from the root of a record's body: no wildcard, filter or index. */
export type FieldPath = readonly string[];
export type ColumnCellKind = 'text' | 'number' | 'bool' | 'age' | 'time' | 'status';
export interface ColumnHint {
  id: string;
  /** Plugin text: render it as text. */
  title: string;
  path: FieldPath;
  cell: ColumnCellKind;
  /** 0 is always shown; 1 is for wide screens. */
  priority: 0 | 1;
  description?: string;
}
/** Where the conditions of a record are, and which member of each holds what. */
export interface ConditionsHint {
  path: FieldPath;
  type: string;
  /** Absent where `withoutStatus` says that the conditions have none. */
  status?: string;
  /** The conditions of the type have no status member: each is listed while it holds, and is drawn with no verdict of its own. */
  withoutStatus?: boolean;
  reason?: string;
  message?: string;
  time?: string;
}
/** The word a condition of one type reads as, for each of its two states. A state with no word has none. */
export interface StatusCondition {
  type: string;
  true?: string;
  false?: string;
}
/**
 * The presentation of a type, as far as the host may draw it. `columns`, `createdField`, `statusField`, `leavingField` and
 * `conditionsField` name values of a record, so the host serves them only once it has found from the type's schema that
 * the values are not secret; `statusConditions` travels only with `conditionsField`. A type with no schema has none. A
 * catalog read before anything read the schema has none, and a later read may have them: opening a list reads the schema
 * beside it. When a hint no longer holds, the window drops it from the catalog it keeps. A missing member has no default.
 */
export interface TypePresentation {
  columns?: readonly ColumnHint[];
  createdField?: FieldPath;
  statusField?: FieldPath;
  /** Where the time is at which the object was asked to go. While a record has an RFC 3339 time there, the host says Deleting for its status. */
  leavingField?: FieldPath;
  /** A status word's role. A word that is not named has none. */
  statusRoles?: { readonly [word: string]: 'healthy' | 'running' | 'progress' | 'attention' | 'error' | 'stopped' | 'info' };
  conditionsField?: ConditionsHint;
  /**
   * The words read from a record's conditions, in order: the first listed type that the record has decides, by the word
   * for its status. With no such word `statusField` applies, and no later entry is tried.
   */
  statusConditions?: readonly StatusCondition[];
  /** Paths the server owns: a person never writes them. */
  readOnlyPaths?: readonly FieldPath[];
  /** The plugin's own grouping word. The host reads nothing from it. */
  group?: string;
  /** `'none'`: the type is listed only where its plugin lists it. */
  list?: 'none';
}
export interface CatalogRequest { route: AccessRoute; refresh?: boolean }
/** Provider metadata never grants authority or permission to share identity. */
export interface NativeAuthorityHint { scheme: string; id: string; continuity: 'connectionLocal' | 'stableNative' }
export interface Catalog {
  provider: string;
  types: readonly ResourceType[];
  revision: string;
  coverage: Coverage;
  /** Selectors of types that the provider could not read: a type that is not listed and that one of them matches may be there. */
  unread?: readonly string[];
}
export interface ReadTarget {
  route: AccessRoute;
  provider: string;
  authority: string;
  type: string;
  scope: QueryScope;
  representation: string;
}
export interface GetRequest { route: AccessRoute; reference: ResourceReference; representation: string }
export interface EnumerateRequest { target: ReadTarget; pageSize: number; cursor?: string }
export interface NativeQueryRequest {
  target: ReadTarget;
  language: string;
  query: Value;
  pageSize: number;
  cursor?: string;
}
export interface Coverage {
  kind: string;
  paths: readonly string[];
  reason?: string;
  /** Acquisition coverage kind before the view cut the body. Paths and reason always describe acquisition. */
  projectedFrom?: string;
  /** The fields that the reader named of a body that the view cut, as JSON pointers. One that the body does not have is one that the object does not have, as far as the paths let the acquisition say. */
  fields?: readonly string[];
}
export interface Count { kind: string; value?: string }
export interface Record {
  reference: ResourceReference;
  body: Value;
  representation: Representation;
  coverage: Coverage;
  sourceRevision?: string;
}
/** Bounded native acquisition page. Its cursor is not a host query cursor. */
export interface SourcePage {
  records: readonly Record[];
  nextCursor?: string;
  count: Count;
  coverage: Coverage;
  consistency: string;
  sourceRevision?: string;
}
export interface MutationRequest {
  route: AccessRoute;
  reference: ResourceReference;
  operation: string;
  input: Value;
  expectedRevision?: string;
}
/** A type target selects query scope without inventing an instance address. */
export interface TypeActionTarget {
  provider: string;
  authority: string;
  type: string;
  scope: QueryScope;
}
export type ActionRequest = {
  route: AccessRoute;
  action: string;
  input: Value;
  /** Retained advertised metadata; omission supplies no descriptor expectation. */
  expectedDescriptor?: ActionDescriptor;
} & (
  | { reference: ResourceReference; typeTarget?: never }
  | { reference?: never; typeTarget: TypeActionTarget }
);
/**
 * An action of the plugin itself: it is on no resource and no type, and reads no connection. The empty connection is said, so that a request that lost its connection is never taken for one.
 * The plugin lists such actions apart from those of its connections, and its handler is given no client of any connection.
 */
export type PluginActionRequest = Omit<ActionRequest, 'route' | 'reference' | 'typeTarget'> & {
  route: { connection: '' };
  reference?: never;
  typeTarget?: never;
};
