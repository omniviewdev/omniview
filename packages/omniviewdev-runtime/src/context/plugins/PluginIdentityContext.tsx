import React from 'react';

/**
 * The plugin whose code the host is drawing, as the host says it from the mount it performs (the bundle's own id). `useBinding` names this plugin in a graph binding. The host provides it around every surface that mounts a plugin's React code; a plugin's
 * code passes nothing in. It is an attribution and no proof: plugin code shares the window's JS realm and could render a provider of its own.
 */
export const PluginIdentityContext = React.createContext<string | undefined>(undefined);
