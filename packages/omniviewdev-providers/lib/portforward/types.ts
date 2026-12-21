import React from 'react';

export type PortForwardContextObject = Record<string, unknown>;

export const PortForwardContext = React.createContext<PortForwardContextObject | undefined>(undefined);

PortForwardContext.displayName = 'PortForwardContext';
