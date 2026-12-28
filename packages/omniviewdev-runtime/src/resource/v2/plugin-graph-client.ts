import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
  GraphActionRunsRequest,
  GraphActionRunsResult,
  GraphCatalogRequest,
  GraphCatalogResult,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverageRequest,
  GraphCoverage,
  GraphCoverageResult,
  GraphDependents,
  GraphDependentsRequest,
  GraphDiffRequest,
  GraphEdge,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphHistoryInfo,
  GraphHistoryInfoRequest,
  GraphHistoryRequest,
  GraphHistoryResult,
  GraphLinked,
  GraphLinkedRequest,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphNode,
  GraphPath,
  GraphPathRequest,
  GraphTarget,
} from './graph-history';

// The host's reads of the graph for a plugin's page (`PluginGraphService`): each names the plugin of the page, and the host holds the read to that plugin's own connections. The host's runtime makes `ctx.graph` over these; a plugin's bundle never
// imports them.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.PluginGraphService';

function read<Answer>(
  method: string,
  plugin: string,
  request: unknown,
  subject?: GraphTarget,
): CancellablePromise<Answer> {
  return Call.ByName(
    `${service}.${method}`,
    subject === undefined ? { plugin } : { plugin, subject },
    request,
  );
}

export const Info = (
  plugin: string,
  request: GraphHistoryInfoRequest,
): CancellablePromise<GraphHistoryInfo> => read('Info', plugin, request);
export const Neighbourhood = (
  plugin: string,
  request: GraphNeighbourhoodRequest,
): CancellablePromise<GraphNeighbourhood> => read('Neighbourhood', plugin, request);
/** `subject` is that of the page a view of the plugin is on, when `request` is rooted at it: the answer is then of the plugin's own resources that a key links to it. */
export const Linked = (
  plugin: string,
  request: GraphLinkedRequest,
  subject?: GraphTarget,
): CancellablePromise<GraphLinked> => read('Linked', plugin, request, subject);
/** One selection of the links of a page's subject that a contributor asks about: one offer or one condition of its bindings. */
export type LinkedAsk = {
  readonly id: string;
  readonly kinds: readonly string[];
  readonly relationships?: readonly string[];
  readonly weak?: boolean;
  /** The plugin of the page's connection, for an ask of types that it lends. */
  readonly of?: string;
};
export type ContributionRequest = {
  readonly links?: 'strong' | 'all';
  readonly asks: readonly LinkedAsk[];
};
/** The answer to one ask: the verdict, over every match, and the first matches, each with its handle. `edges[i]` is the one of `nodes[i]`. */
export type AskAnswer = {
  readonly id: string;
  readonly linked: 'yes' | 'no' | 'unknown';
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  readonly truncated: boolean;
  /** What of the ask's types is not listed yet. */
  readonly coverage: GraphCoverage;
  /** A type of the ask that the contributor's plugin does not have. */
  readonly refused?: string;
  /** The types of an ask of another plugin that are not shared with the contributor. */
  readonly notLent?: readonly string[];
};
export type ContributionAnswer = {
  readonly unrecorded?: boolean;
  readonly asks: readonly AskAnswer[];
};

/** The read of a page's subject for a plugin that contributes to the page: the plugin's own resources, or those of the types it is lent, that the subject is linked to, per ask (`PluginGraphService.Contribution`). */
export const Contribution = (
  plugin: string,
  subject: GraphTarget,
  request: ContributionRequest,
): CancellablePromise<ContributionAnswer> =>
  Call.ByName(`${service}.Contribution`, { plugin, subject }, request);
/** What the handle of a row of [Contribution] names, for the plugin the row was given to (`PluginGraphService.Open`): a resource of that plugin, or of a type it is lent, by its route and reference. */
export const Open = (plugin: string, handle: string): CancellablePromise<GraphTarget> =>
  Call.ByName(`${service}.Open`, { plugin }, handle);
export const History = (
  plugin: string,
  request: GraphHistoryRequest,
): CancellablePromise<GraphHistoryResult> => read('History', plugin, request);
export const Changes = (
  plugin: string,
  request: GraphChangesRequest,
): CancellablePromise<GraphChanges> => read('Changes', plugin, request);
export const Find = (plugin: string, request: GraphFindRequest): CancellablePromise<GraphMatches> =>
  read('Find', plugin, request);
export const Path = (plugin: string, request: GraphPathRequest): CancellablePromise<GraphPath> =>
  read('Path', plugin, request);
export const Diff = (plugin: string, request: GraphDiffRequest): CancellablePromise<GraphChanges> =>
  read('Diff', plugin, request);
export const Explain = (
  plugin: string,
  request: GraphExplainRequest,
): CancellablePromise<GraphExplanation> => read('Explain', plugin, request);
export const Dependents = (
  plugin: string,
  request: GraphDependentsRequest,
): CancellablePromise<GraphDependents> => read('Dependents', plugin, request);
export const Coverage = (
  plugin: string,
  request: GraphCoverageRequest,
): CancellablePromise<GraphCoverageResult> => read('Coverage', plugin, request);
export const Catalog = (
  plugin: string,
  request: GraphCatalogRequest,
): CancellablePromise<GraphCatalogResult> => read('Catalog', plugin, request);
export const ActionRuns = (
  plugin: string,
  request: GraphActionRunsRequest,
): CancellablePromise<GraphActionRunsResult> => read('ActionRuns', plugin, request);
