import { createContext, type ReactNode } from 'react';

export const SheetMark = createContext<ReactNode>(undefined);

export type SheetMarkProviderProps = {
  /** A word at the end of the title's row of every `Sheet` and `ConfirmDialog` below, read with its description. Nothing where a dialog says it itself. */
  readonly mark: ReactNode;
  readonly children?: ReactNode;
};

/** Marks the dialogs of a page with what a person must not miss of the place that they are about. The host puts it around the pages of a connection, so that a dialog of a plugin says that the connection is production. */
export function SheetMarkProvider({ mark, children }: SheetMarkProviderProps) {
  return <SheetMark value={mark}>{children}</SheetMark>;
}
