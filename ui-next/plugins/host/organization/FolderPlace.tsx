import type { HomeConnectionRow } from '../home/Home';
import type { FolderPanelProps } from './FolderPanel';
import { FolderPanel } from './FolderPanel';
import { FolderSheet, type FolderSheetProps } from './FolderSheet';

/** What a person does to a folder that needs more than a press: a connection that looks for one, or the sheet of one. */
export type FolderWork =
  | { readonly do: 'file'; readonly connection: HomeConnectionRow }
  | FolderSheetProps['of'];

export default function FolderPlace({
  work,
  ...rest
}: Omit<FolderSheetProps, 'of'> &
  Omit<FolderPanelProps, 'connection'> & { readonly work: FolderWork }) {
  return work.do === 'file' ? (
    <FolderPanel connection={work.connection} {...rest} />
  ) : (
    <FolderSheet of={work} {...rest} />
  );
}
