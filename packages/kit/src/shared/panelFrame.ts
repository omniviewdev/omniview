import { createContext } from 'react';

/** What a section of a fixed height (`SectionCard` with `rows`) tells the body in it, and is told by it (`PanelBody`). */
export type PanelFrame = {
  readonly title: string;
  /** Who fills the section, where it is another than the page's owner. */
  readonly by: string | undefined;
  /** A muted fragment of the heading: when what is shown was read. */
  readonly note: (text: string | undefined) => void;
};

export const PanelFrameContext = createContext<PanelFrame | undefined>(undefined);
