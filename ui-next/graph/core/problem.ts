import { ErrorTypes, parseAppError } from '@omniviewdev/runtime/ui/v1';
import { line } from '../../shell/core/notices/text';

// What went wrong with a read, in the host's own words. A failed read is shown in the page with a way to ask again; it is never drawn as an empty graph. The sentence is the host's (`AppError.detail`, which the host admits to a
// person before it sends it: a history file's path is never in it) cleaned to one line; a value that is not the host's error says nothing of its own text.

export type Problem = {
  /**
   * `not-found`: the host has no history for what was asked (a resource that was never recorded, or did not exist then, and one the person may not read are answered alike). `forbidden`: the host refused the window the read (the class `FORBIDDEN`, and no other
   * refusal). `cancelled`: the host ended the read. `other`: anything else.
   */
  readonly kind: 'not-found' | 'forbidden' | 'cancelled' | 'other';
  /** The host's title and sentence, when it gave them. */
  readonly title: string;
  readonly detail: string;
  /** The request's id, for a person who reports it. */
  readonly requestId: string | undefined;
};

const KINDS: ReadonlyMap<string, Problem['kind']> = new Map([
  [ErrorTypes.RESOURCE_NOT_FOUND, 'not-found'],
  [ErrorTypes.RESOURCE_FORBIDDEN, 'forbidden'],
  [ErrorTypes.CANCELLED, 'cancelled'],
]);

export function problemOf(error: unknown): Problem {
  const problem = parseAppError(error);
  return {
    kind: KINDS.get(problem.type) ?? 'other',
    title: line(problem.title, 120),
    detail: line(problem.detail, 300),
    requestId: problem.requestId === undefined || problem.requestId === '' ? undefined : line(problem.requestId, 80),
  };
}
