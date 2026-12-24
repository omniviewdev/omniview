import { OperationsBody } from '../../../shell/panel/operations/OperationsBody';
import type { Operations } from '../../../shell/panel/operations/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import { FindingDetail } from '../checks/FindingDetail';
import type { HostProblems } from '../problems/store';

// The body of the Operations tool of a window, loaded when the tool is first drawn, with the sheet of the finding that a run was for.

export default function OperationsTool({ operations, problems, open }: { readonly operations: Operations; readonly problems: HostProblems; readonly open: OpenSubject }) {
  return <OperationsBody operations={operations} open={open} finding={(finding, close) => <FindingDetail host={problems} finding={finding} open={open} close={close} />} />;
}
