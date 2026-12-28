import { useFindings, type FindingsV1 } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { fakeFindingService } from '../checks/testing';
import { pageFindingsOf } from './findingsHost';
import { createHostProblems } from '../problems/store';
import { fakeProblemsService } from '../problems/testing';

// The code that reads the findings is a chunk of its own. A file of its own, for here it does not come.
vi.mock('../checks/objectFindings', () => {
  throw new Error('The chunk did not come.');
});

afterEach(() => {
  cleanup();
});

describe('what a page reads of its findings when the code that reads them cannot be loaded', () => {
  it('is unavailable, and not loading for ever', async () => {
    const problems = createHostProblems(
      fakeProblemsService(fakeFindingService()).api,
      (plugin) => plugin,
      () => undefined,
    );
    const handle = pageFindingsOf(problems)('alpha');
    const said: FindingsV1[] = [];
    function Reads() {
      said[0] = useFindings(handle, {
        pluginID: 'alpha',
        route: { connection: 'c-1' },
        reference: {
          address: {
            provider: 'p',
            authority: 'a-1',
            type: 'group::v1::Widget',
            id: 'w-1',
            scope: [],
          },
        },
      });
      return null;
    }

    render(<Reads />);
    await act(async () => {
      await vi.dynamicImportSettled();
    });

    expect(said[0]).toEqual({ state: 'unavailable' });
  });
});
