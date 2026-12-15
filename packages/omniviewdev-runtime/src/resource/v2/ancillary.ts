// Handwritten projection of plugin-sdk/pkg/resource/v2/ancillary_types.go.
import type { AccessRoute, ResourceReference, ScopeEntry } from './domain';
import type { Connection } from '../../bindings/github.com/omniviewdev/plugin-sdk/pkg/types/models';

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
  | 'streamingActions'
  | 'sourceSessions';
export interface FeatureSet {
  traits: readonly Feature[];
}

/** Explicit host-owned desired state, never a replay of native discovery snapshots. */
export interface ConnectionOverlay {
  upserts: readonly Connection[];
  disabledIDs: readonly string[];
}

export interface ResourceGroup {
  id: string;
  name: string;
  description: string;
  icon: string;
  resources: readonly string[];
}
export interface ResourceDefinition {
  columnDefs: readonly ColumnDefinition[];
}
export interface ColumnDefinition {
  id: string;
  header: string;
  accessor: string;
  accessorPriority?: string;
  colorMap?: { [key: string]: string };
  color?: string;
  align?: string;
  hidden?: boolean;
  width?: number;
  formatter?: string;
  component?: string;
  componentParams?: unknown;
  resourceLink?: ResourceLink;
  valueMap?: { [key: string]: string };
}
export interface ResourceLink {
  type?: string;
  typeAccessor?: string;
  typeMap?: { [key: string]: string };
  idAccessor: string;
  scopeAccessors: readonly ScopeExtractor[];
  displayId: boolean;
}
export interface ResourceOperationError {
  code: string;
  title: string;
  message: string;
  suggestions?: readonly string[];
}
export type HealthStatus = 'healthy' | 'degraded' | 'unhealthy' | 'pending' | 'unknown';
export type EventSeverity = 'normal' | 'warning' | 'error';
export interface HealthCondition {
  type: string;
  status: string;
  reason?: string;
  message?: string;
  lastProbeTime?: string;
  lastTransitionTime?: string;
}
export interface ResourceHealth {
  status: HealthStatus;
  reason?: string;
  message?: string;
  since?: string;
  conditions?: readonly HealthCondition[];
}
export interface ResourceEvent {
  type: EventSeverity;
  reason: string;
  message: string;
  source?: string;
  count?: number;
  firstSeen: string;
  lastSeen: string;
}
export type CoreRelationshipType =
  | 'owns'
  | 'runs_on'
  | 'uses'
  | 'exposes'
  | 'manages'
  | 'member_of'
  | 'selects'
  | 'same_resource'
  | 'backed_by'
  | 'authenticates_with'
  | 'issued_by';
/** A core type, or a plugin's own relation named `<plugin>.<name>`. */
export type RelationshipType = CoreRelationshipType | `${string}.${string}`;
/** '' is outgoing; `same_resource` alone is 'symmetric'. */
export type EdgeDirection = '' | 'incoming' | 'symmetric';
export type ExtractorMethod = 'fieldPath' | 'labelSelector' | 'labelSelectorObject';
export interface RelationshipExtractor {
  method: ExtractorMethod;
  fieldPath?: string;
  labelSelector?: { [key: string]: string };
}
export interface ScopeExtractor {
  dimension: string;
  fieldPath: string;
}
export interface RelationshipDescriptor {
  type: RelationshipType;
  targetType: string;
  label: string;
  inverseLabel?: string;
  cardinality?: string;
  direction?: EdgeDirection;
  extractor?: RelationshipExtractor;
  targetScope: readonly ScopeEntry[];
  scopeExtractors: readonly ScopeExtractor[];
}
export interface RelationshipTarget {
  reference: ResourceReference;
  route: AccessRoute;
  displayName?: string;
}
export interface ResolvedRelationship {
  descriptor: RelationshipDescriptor;
  targets: readonly RelationshipTarget[];
}
