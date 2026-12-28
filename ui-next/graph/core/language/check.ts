import type { GraphDiagnostic, GraphStatementRequest } from '@omniviewdev/runtime/models';
import { createLane } from '../lane';
import type { HistoryPort, Timers } from '../types';

/** Independent of Run: the only thing a check can publish is a diagnostic (or
 * that there was none), never a plan, budget, answer or transport failure. */
export function createCheck(timers: Timers, statement: HistoryPort['statement']) {
  const lane = createLane(statement);
  let cancel: (() => void) | undefined;
  const stop = () => {
    cancel?.();
    cancel = undefined;
    lane.stop();
  };

  return {
    stop,
    schedule(
      prepare: () => GraphStatementRequest | undefined,
      done: (diagnostic: GraphDiagnostic | null) => void,
      failed: (error: unknown) => void,
    ) {
      stop();
      cancel = timers.after(500, () => {
        cancel = undefined;
        const request = prepare();
        if (request !== undefined) {
          lane.start(request.text, { ...request, explain: true }, (outcome) => {
            if (outcome.ok) {
              done(outcome.answer.diagnostic);
            } else {
              failed(outcome.error);
            }
          });
        }
      });
    },
  };
}
