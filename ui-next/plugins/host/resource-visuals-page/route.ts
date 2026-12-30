import { HOST_PLUGIN } from '../../../shell/hostPages';

// The page's place in the window, apart from its code: the window names it at every start, and loads the page when it is opened.

export const RESOURCE_VISUALS_PAGE = 'resource-visuals';
export const RESOURCE_VISUALS_ROUTE = {
  plugin: HOST_PLUGIN,
  contribution: RESOURCE_VISUALS_PAGE,
} as const;
