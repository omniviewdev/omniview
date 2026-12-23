import { Call, type CancellablePromise } from '@wailsio/runtime';
import type {
  GraphActionRunsRequest,
  GraphActionRunsResult,
  GraphCatalogRequest,
  GraphCatalogResult,
  GraphChanges,
  GraphChangesRequest,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDependents,
  GraphDependentsRequest,
  GraphDiffRequest,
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
  GraphPath,
  GraphPathRequest,
  GraphTarget,
} from './graph-history';

// The host's reads of the graph for a plugin's page (`PluginGraphService`): each names the plugin of the page, and the host holds the read to that plugin's own connections. The host's runtime makes `ctx.graph` over these; a plugin's bundle never
// imports them.

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.PluginGraphService';

function read<Answer>(method: string, plugin: string, request: unknown): CancellablePromise<Answer> {
  return Call.ByName(`${service}.${method}`, { plugin }, request);
}

export const Info = (plugin: string, request: GraphHistoryInfoRequest): CancellablePromise<GraphHistoryInfo> => read('Info', plugin, request);
export const Neighbourhood = (plugin: string, request: GraphNeighbourhoodRequest): CancellablePromise<GraphNeighbourhood> => read('Neighbourhood', plugin, request);
export const Linked = (plugin: string, request: GraphLinkedRequest): CancellablePromise<GraphLinked> => read('Linked', plugin, request);
/** The read of a page's subject for a plugin that contributes to the page: the plugin's own resources that the subject is linked to (`PluginGraphService.Linked`). */
export const Contribution = (plugin: string, subject: GraphTarget, request: Omit<GraphLinkedRequest, 'target' | 'roots'>): CancellablePromise<GraphLinked> =>
  Call.ByName(`${service}.Linked`, { plugin, subject }, { ...request, target: { pluginID: '', route: { connection: '' } } });
export const History = (plugin: string, request: GraphHistoryRequest): CancellablePromise<GraphHistoryResult> => read('History', plugin, request);
export const Changes = (plugin: string, request: GraphChangesRequest): CancellablePromise<GraphChanges> => read('Changes', plugin, request);
export const Find = (plugin: string, request: GraphFindRequest): CancellablePromise<GraphMatches> => read('Find', plugin, request);
export const Path = (plugin: string, request: GraphPathRequest): CancellablePromise<GraphPath> => read('Path', plugin, request);
export const Diff = (plugin: string, request: GraphDiffRequest): CancellablePromise<GraphChanges> => read('Diff', plugin, request);
export const Explain = (plugin: string, request: GraphExplainRequest): CancellablePromise<GraphExplanation> => read('Explain', plugin, request);
export const Dependents = (plugin: string, request: GraphDependentsRequest): CancellablePromise<GraphDependents> => read('Dependents', plugin, request);
export const Coverage = (plugin: string, request: GraphCoverageRequest): CancellablePromise<GraphCoverageResult> => read('Coverage', plugin, request);
export const Catalog = (plugin: string, request: GraphCatalogRequest): CancellablePromise<GraphCatalogResult> => read('Catalog', plugin, request);
export const ActionRuns = (plugin: string, request: GraphActionRunsRequest): CancellablePromise<GraphActionRunsResult> => read('ActionRuns', plugin, request);
