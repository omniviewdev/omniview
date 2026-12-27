import { createContext } from 'react';

export type PanelNote = { readonly text: string; readonly retry?: (() => void) | undefined };

/** What a section of a fixed height (`SectionCard` with `rows`) tells the body in it, and is told by it (`PanelBody`). */
export type PanelFrame = {
  readonly title: string;
  /** Who fills the section, where it is another than the page's owner. */
  readonly by: string | undefined;
  /** A muted fragment of the heading, such as when what is shown was read, with the command that reads again where the last read failed. */
  readonly note: (note: PanelNote | undefined) => void;
};

export const PanelFrameContext = createContext<PanelFrame | undefined>(undefined);
