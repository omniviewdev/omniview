import { createContext } from 'react';

/** Takes the Tab stop of the panel for a part that is all of it and scrolls in its place. The function it answers with gives the stop back. */
export type TakePanelStop = () => () => void;
export const PanelStop = createContext<TakePanelStop | undefined>(undefined);
