import { cleanup, render } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import type { Environment } from '../../../shell/organization/types';
import { EnvironmentMark } from './EnvironmentMark';

afterEach(cleanup);

it.each<[Environment, string, boolean]>([
  [{ word: 'Production', production: true }, 'Production', true],
  [{ word: 'Staging', production: false }, 'Staging', false],
  [{ word: 'Staging', production: false, doubt: 'replaced' }, 'Staging?', true],
  [{ word: 'Staging', production: false, doubt: 'unread' }, 'Staging?', true],
  [{ word: 'Not known here', doubt: 'unread' }, 'Not known here', true],
])('Home says %j as every question does', (environment, word, onAPlate) => {
  const { container } = render(<EnvironmentMark environment={environment} />);
  expect(container.textContent).toBe(word);
  expect(container.querySelector('[data-shell-part="plate"]') !== null).toBe(onAPlate);
});
