import { createContext } from 'react';

/** What a section of a fixed height (`SectionCard` with `rows`) tells the body in it (`PanelBody`). */
export type PanelFrame = {
  readonly title: string;
  /** Who fills the section, where it is another than the page's owner. */
  readonly by: string | undefined;
};

export const PanelFrameContext = createContext<PanelFrame | undefined>(undefined);
