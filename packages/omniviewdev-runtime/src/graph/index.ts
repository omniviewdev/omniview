// What a window and a plugin share of drawing the graph the host's history answers: the scene of a neighbourhood as the canvas draws it, the rows and comparisons of the versions of a resource, and what a read made again does with what a page holds. Each helper is pure,
// reads the hub's answers as plain data (`./read`) and takes the caller's words as an argument. The built-in lenses provide default labels. The host's Graph page and a plugin's pages are its callers, so that there is one copy of each.
export { graphHintAttributes, graphLensChoices } from './hints';
export { graphAgesMatter } from './graphChips';
export { graphAttributes, graphLenses, offeredGraphLenses } from './lenses';
export type { GraphGroupBy, GraphLens } from './lenses';
export { calledOf, NAME_FACT, recordedName } from './names';
export { relationWords } from './relations';
export { roleOf } from './roles';
export { ghostOf, hueOf, idOfEdge, projectGraph, sceneOf, visualOf, withGhost } from './scene';
export type {
  GraphProjection,
  GraphProjectionEdge,
  GraphProjectionOptions,
  NamedResource,
  Scene,
  SceneEdge,
  SceneGhost,
  SceneKindFacet,
  SceneNode,
  SceneOptions,
  SceneRelationshipFacet,
  SceneStub,
  SceneWords,
} from './scene';
export type { GraphKit } from './kit';
export type { SceneMissing } from './missing';
export { isStubId, stubNamesOf } from './stubs';
export {
  axisChangesOf,
  joinTail,
  joinVersions,
  membersOf,
  sameNeighbourhood,
  settledMillis,
} from './refresh';
export type { ChangesTail } from './refresh';
export {
  defaultVersionRow,
  gapSpansOf,
  instantOfVersionRow,
  notedGroups,
  versionDetailOf,
  versionRowsOf,
  versionsCompare,
} from './versions';
export type {
  RemovalEntry,
  VersionCause,
  VersionCompare,
  VersionDetail,
  VersionEntry,
  VersionRowEntry,
  VersionRows,
  VersionWords,
} from './versions';
export { recordedOfVersion, versionAt } from './recorded';
export type { RecordedFact, RecordedVersion, RecordedWhen } from './recorded';
export type {
  ReadChange,
  ReadChanges,
  ReadCoverageResult,
  ReadDetails,
  ReadEdge,
  ReadEndReason,
  ReadGap,
  ReadNeighbourhood,
  ReadNode,
  ReadNodeState,
  ReadPopulation,
  ReadReference,
  ReadResource,
  ReadVersion,
} from './read';
