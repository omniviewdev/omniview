import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { runAction } from '../../../../packages/omniviewdev-runtime/src/action/service';
import type { ChecksAnswer, CoverageAnswer, Explanation, SuppressionsAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/models';
import * as checks from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/checks/desktop/service';
import type { Row, SearchAnswer, SubjectAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import * as problems from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/service';
import { openExternal } from '../openExternal';

/** The host's plugin id, under which its own actions are run. */
const HOST = 'omniview';

/** What a finding's sheet and the section of a resource's findings ask of the host: every request is one JSON text, which the host reads strictly. */
export type FindingApi = {
  /** One finding, with its check. Refused with `NOT_FOUND` where the host holds it no more or serves its connection no longer. */
  readonly explain: (encoded: string) => PromiseLike<Explanation | null>;
  /** What the checks of a connection cover. */
  readonly coverage: (encoded: string) => PromiseLike<CoverageAnswer | null>;
  /** The checks of the plugin of a connection, as the connection runs them. */
  readonly checks: (encoded: string) => PromiseLike<ChecksAnswer | null>;
  readonly suppressions: (encoded: string) => PromiseLike<SuppressionsAnswer | null>;
  /** The rows of the list of problems that are of one resource. */
  readonly subject: (encoded: string) => PromiseLike<SubjectAnswer | null>;
  /** The row of the list of problems, which alone says that it is snoozed. */
  readonly problem: (encoded: string) => PromiseLike<Row | null>;
  /** One page of a search of that list, for the row of a finding that no row was opened from. */
  readonly search: (encoded: string) => PromiseLike<SearchAnswer | null>;
  /** Runs an action of the host: the host asks the person before it changes anything. */
  readonly run: (encoded: string) => PromiseLike<unknown>;
  /** Calls `changed` when findings may be others, the window reaching its host again among them. Answers the function that stops it. */
  readonly onChange: (changed: () => void) => () => void;
  readonly openLink: (url: string) => Promise<void>;
};

/** The services' own calls and event. Needs the Wails runtime, so nothing tests it: the sheet's tests use a fake. */
export const productionFindingApi: FindingApi = {
  explain: async (encoded) => checks.Explain(encoded),
  coverage: async (encoded) => checks.Coverage(encoded),
  checks: async (encoded) => checks.ListChecks(encoded),
  suppressions: async (encoded) => checks.Suppressions(encoded),
  subject: async (encoded) => problems.ForSubject(encoded),
  problem: async (encoded) => problems.Get(encoded),
  search: async (encoded) => problems.Search(encoded),
  run: async (encoded) => runAction(HOST, 'host', encoded),
  onChange: (changed) => {
    const stops = [Events.On('checks:findings', () => {
      changed();
    }), onEventsReconnect(changed)];
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
  openLink: openExternal,
};
