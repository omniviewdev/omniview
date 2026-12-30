import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterEach, describe, expect, it, vi } from 'vitest';
import type { PageContextV1 } from '../../../shell/core/context';
import type { PageShared } from './publisher';
import { SharingPanel } from './SharingItem';

// What the status item's popover says of what was sent, and the two things a person can do in it.

/** The source of axe-core, from the kit package that depends on it (the root has none). */
const AXE = readFileSync(
  createRequire(
    path.join(
      path.dirname(fileURLToPath(import.meta.url)),
      '../../../../packages/kit/package.json',
    ),
  ).resolve('axe-core/axe.min.js'),
  'utf8',
);

type Axe = {
  readonly run: (
    node: Element,
    options: unknown,
  ) => Promise<{ readonly violations: readonly unknown[] }>;
};

afterEach(cleanup);

const address = (id: string) => ({
  provider: 'acme',
  authority: 'native',
  type: 'widgets',
  scope: [],
  id,
});

const record: PageContextV1 = {
  v: 1,
  visit: 1,
  page: {
    plugin: 'acme',
    contribution: 'sprocket',
    kind: 'detail',
    title: '<img src=x> alpha',
    crumbs: [],
  },
  connection: 'north',
  subject: {
    kind: 'resource',
    route: { connection: 'north' },
    reference: { address: address('a') },
    label: 'Sprocket <b>A</b>',
  },
  focus: {
    kind: 'resource',
    route: { connection: 'north' },
    reference: { address: address('unnamed-b') },
  },
  selection: {
    count: 40,
    subjects: [
      {
        kind: 'resource',
        route: { connection: 'north' },
        reference: { address: address('c') },
        label: 'Sprocket C',
      },
    ],
  },
  unsaved: false,
};

const shared: PageShared = {
  sharing: 'selection',
  sent: { record: JSON.stringify(record), at: Date.UTC(2026, 2, 1, 10) },
};

function draw(value: PageShared = shared, stop = vi.fn(async () => undefined), change = vi.fn()) {
  const view = render(<SharingPanel shared={value} stop={stop} change={change} />);
  return { ...view, stop, change };
}

describe('the popover of what is shared', () => {
  it('says how much is shared, and the title and subject labels of what was sent, as text', () => {
    const { container } = draw();

    expect(
      screen.getByText(
        'Agents can be told the page you have open and what you have selected on it.',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('<img src=x> alpha')).toBeInTheDocument();
    expect(screen.getByText('Sprocket <b>A</b>')).toBeInTheDocument();
    expect(screen.getByText('unnamed-b')).toBeInTheDocument();
    expect(screen.getByText('Sprocket C')).toBeInTheDocument();
    expect(screen.getByText('40 selected')).toBeInTheDocument();
    expect(screen.getByText(/^Last given to Omniview at /)).toBeInTheDocument();
    expect(container.querySelector('img, b')).toBeNull();
    expect(
      screen.getByText(
        'Among other details, this is what this window sent, not what an agent may see.',
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Stopping does not take back what an agent has already read.'),
    ).toBeInTheDocument();
  });

  it('says that nothing was sent', () => {
    draw({ sharing: 'page', sent: undefined });

    expect(screen.getByText('Agents can be told the page you have open.')).toBeInTheDocument();
    expect(screen.getByText('This window has sent nothing yet.')).toBeInTheDocument();
    expect(screen.queryByText(/what this window sent/)).toBeNull();
  });

  it('stops sharing once for a press, and leads to the setting, by the keyboard', async () => {
    const answer = Promise.withResolvers<undefined>();
    const { stop, change } = draw(
      shared,
      vi.fn(async () => answer.promise),
    );
    const user = userEvent.setup();

    await user.tab();
    expect(screen.getByRole('button', { name: 'Stop sharing' })).toHaveFocus();
    await user.keyboard('{Enter}{Enter}');
    expect(stop).toHaveBeenCalledTimes(1);
    await user.tab();
    await user.keyboard('{Enter}');
    expect(change).toHaveBeenCalledTimes(1);
    await act(async () => {
      answer.resolve(undefined);
    });
  });

  it('keeps the button and says so when the host does not stop', async () => {
    draw(
      shared,
      vi.fn(async () => {
        throw new Error('not saved');
      }),
    );
    const user = userEvent.setup();

    await user.click(screen.getByRole('button', { name: 'Stop sharing' }));

    expect(await screen.findByRole('alert')).toHaveTextContent('Couldn’t stop sharing');
    expect(screen.getByRole('button', { name: 'Stop sharing' })).toBeEnabled();
  });

  it('has nothing that axe reports', async () => {
    const { container } = draw();
    new Function('window', AXE)(window);

    const { violations } = await (Reflect.get(window, 'axe') as Axe).run(container, {
      rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
    });

    expect(violations).toEqual([]);
  });
});
