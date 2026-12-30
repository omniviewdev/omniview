import type { HomeConnectionRow, HomeFolder } from '../home/Home';
import type { FolderPanelProps } from './FolderPanel';
import { FolderPanel } from './FolderPanel';
import { FolderSheet, type FolderSheetProps } from './FolderSheet';

/** What a person does to a folder that needs more than a press: connections that look for one, or the sheet of one. */
export type FolderWork =
  | {
      readonly do: 'file';
      readonly connections: readonly HomeConnectionRow[];
      /** The folder that they are moved out of. */
      readonly from?: HomeFolder | undefined;
      readonly unseen?: number | undefined;
    }
  | FolderSheetProps['of'];

export default function FolderPlace({
  work,
  ...rest
}: Omit<FolderSheetProps, 'of'> &
  Omit<FolderPanelProps, 'connections' | 'from' | 'unseen'> & { readonly work: FolderWork }) {
  return work.do === 'file' ? (
    <FolderPanel {...rest} connections={work.connections} from={work.from} unseen={work.unseen} />
  ) : (
    <FolderSheet of={work} {...rest} />
  );
}
