import { MenuHost } from '@omniviewdev/kit';
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import checking from '../../../../backend/pkg/problems/desktop/testdata/search_checking.json';
import nothing from '../../../../backend/pkg/problems/desktop/testdata/search_nothing.json';
import type { SearchAnswer } from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { ProblemsBody } from '../../../shell/panel/problems/ProblemsBody';
import type { ProblemsApi } from '../../../shell/panel/problems/hostProblems';
import { createProblemsList } from './list';
import { createHostProblems } from './store';
import { type HostProblems } from '../../../shell/panel/problems/hostProblems';

// The Problems tool over what the host's service really answers: the recordings that its own test holds it to (backend/pkg/problems/desktop/checking_test.go).

afterEach(cleanup);

const NAMES: Readonly<Record<string, string>> = { 'c-eu': 'staging-eu' };

async function draw(recorded: unknown, connecting: HostProblems['connecting'] = () => []) {
  const api: ProblemsApi = {
    search: async () => recorded as SearchAnswer,
    resolved: async () => null,
    publish: async () => undefined,
    onChange: () => () => undefined,
    findings: async () => new Promise(() => undefined),
  };
  const problems = createProblemsList(
    createHostProblems(
      api,
      (plugin) => plugin,
      (_plugin, id) => NAMES[id],
      connecting,
    ),
  );
  render(
    <MenuHost>
      <ProblemsBody problems={problems} open={vi.fn()} details={() => null} />
    </MenuHost>,
  );
}

describe("the Problems tool over the host's recorded answers", () => {
  it('says which connection it checks while the checks of it have not first answered, over what could not be evaluated', async () => {
    await draw(checking);
    expect(await screen.findByText('Checking staging-eu')).toBeTruthy();
    // What waits is not something that could not be evaluated; what was refused is.
    expect(screen.getByText("Couldn't evaluate (1)")).toBeTruthy();
    expect(screen.queryByText(/\(waiting\)/)).toBeNull();
    expect(screen.queryByText('No problems found')).toBeNull();
  });

  it('checks, and does not say that there is nothing, while a connection is still being made', async () => {
    await draw(nothing, () => [{ plugin: 'alpha', connection: 'c-eu' }]);
    expect(await screen.findByText('Checking staging-eu')).toBeTruthy();
    expect(screen.queryByText('No problems found')).toBeNull();
  });

  it('says that none was found once nothing is being made and nothing is read', async () => {
    await draw(nothing);
    expect(await screen.findByText('No problems found')).toBeTruthy();
  });
});
