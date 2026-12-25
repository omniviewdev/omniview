import { HOST_PLUGIN } from '../../plugins/host/hostPages';

// The page's place in the window, apart from its code: the window names it at every start, and loads the page when it is opened.

export const DATA_SOURCES_PAGE = 'data-sources';
export const DATA_SOURCES_ROUTE = { plugin: HOST_PLUGIN, contribution: DATA_SOURCES_PAGE } as const;
