import { FindingDetail } from '../checks/FindingDetail';
import { ProblemsBody } from '../../../shell/panel/problems/ProblemsBody';
import type { Problems, Resolved } from '../../../shell/panel/problems/types';
import type { OpenSubject } from '../../../shell/panel/subject';
import { createProblemsList } from './list';
import type { HostProblems } from './store';

// The body of the Problems tool of a window, loaded when the tool is first drawn.

/** One list for each window's problems, so that the search and what was read stay while the panel is closed. */
const LISTS = new WeakMap<HostProblems, Problems>();

export default function ProblemsTool({ problems, open, resolved }: { readonly problems: HostProblems; readonly open: OpenSubject; readonly resolved?: Resolved | undefined }) {
  let list = LISTS.get(problems);
  if (list === undefined) {
    list = createProblemsList(problems);
    LISTS.set(problems, list);
  }

  return (
    <ProblemsBody
      problems={list}
      open={open}
      resolved={resolved}
      details={(condition, finding, close) => <FindingDetail key={condition.key} host={problems} row={condition} finding={finding} open={open} close={close} />}
    />
  );
}
