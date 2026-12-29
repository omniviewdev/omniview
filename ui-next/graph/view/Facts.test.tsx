import type { GraphEdge } from '@omniviewdev/runtime/models';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import type { EdgeFacts } from '../core/disclosure';
import type { EdgeExplanationResult, ExplainEdge } from '../core/explainEdge';
import type { Say } from '../core/present';
import { EdgeFactsView } from './Facts';

// The facts of a relationship are of the picture and cost no read. Why it links its ends is the one read of a card: asked when its disclosure opens, once for the line, and never for a card that stays closed.

afterEach(cleanup);

const say: Say = {
  moment: (instant) => `at ${instant}`,
  ago: (instant) => instant,
  agoShort: (instant) => instant,
};
const FACTS: EdgeFacts = {
  strength: 'weak',
  origin: 'keys',
  sense: 'inverse',
  since: '1000',
  until: '2000',
};
const HOP: GraphEdge = {
  source: 0,
  target: 1,
  type: 'selects',
  label: '',
  from: '1000',
  to: '',
  sense: 'forward',
  origin: 'keys',
  via: {
    kind: 'label',
    value: 'app',
    rule: 'selector',
    strength: 'weak',
    with: { kind: 'zone', value: 'west' },
  },
};

/** An explanation that a test answers when it chooses. */
function asking() {
  const answers: Array<(result: EdgeExplanationResult) => void> = [];
  const ask = vi.fn<ExplainEdge>(async () => {
    const { promise, resolve } = Promise.withResolvers<EdgeExplanationResult>();
    answers.push(resolve);
    return promise;
  });
  return {
    ask,
    answer: (result: EdgeExplanationResult, which = -1) => answers.at(which)?.(result),
  };
}

const draw = (explain: ExplainEdge | undefined, id = 'line-1') => (
  <EdgeFactsView facts={FACTS} say={say} id={id} explain={explain} />
);
const trigger = () => screen.getByRole('button', { name: 'Why linked' });

it('says the strength, the source, the direction and the times of a line, and offers no reason when the host cannot give one', () => {
  render(draw(undefined));
  const rows = document.querySelector('[data-graph-facts="edge"]')?.textContent;
  for (const said of [
    'Since',
    'at 1000',
    'Until',
    'at 2000',
    'Strength',
    'Probable',
    'Source',
    'From keys',
    'Direction',
    'Reverse',
  ]) {
    expect(rows, said).toContain(said);
  }

  expect(screen.queryByRole('button', { name: 'Why linked' })).toBeNull();
});

it('leaves out the times that a line does not have', () => {
  render(
    <EdgeFactsView
      facts={{ ...FACTS, since: undefined, until: undefined, origin: 'live' }}
      say={say}
      id="line-1"
      explain={undefined}
    />,
  );
  const rows = document.querySelector('[data-graph-facts="edge"]')?.textContent;
  expect(rows).not.toContain('Since');
  expect(rows).not.toContain('Until');
  expect(rows).toContain('Live');
});

it('asks nothing until its disclosure is opened, asks once for the line, and says what joins its ends', async () => {
  const { ask, answer } = asking();
  render(draw(ask));
  expect(ask).not.toHaveBeenCalled();

  fireEvent.click(trigger());
  expect(ask).toHaveBeenCalledExactlyOnceWith('line-1');
  expect(screen.getByText('Reading…')).toBeDefined();
  answer({ kind: 'ready', hop: HOP });
  expect(await screen.findByText('Joined by keys')).toBeDefined();
  const why = document.querySelector('[data-graph-facts="why"]')?.textContent;
  for (const said of ['Reason', 'Joined by', 'label app + zone west', 'Rule', 'selector']) {
    expect(why, said).toContain(said);
  }

  fireEvent.click(trigger());
  fireEvent.click(trigger());
  expect(
    ask,
    'what a card closed and opened again asks for is the cached read of the picture, not another card’s',
  ).toHaveBeenCalledTimes(2);
  expect(ask.mock.calls.every(([id]) => id === 'line-1')).toBe(true);
});

it.each<[string, EdgeExplanationResult, string]>([
  ['the host cannot say', { kind: 'unavailable' }, 'Explanation unavailable'],
  [
    'the read failed',
    {
      kind: 'failed',
      problem: { kind: 'other', title: 'Broken', detail: '', requestId: undefined },
    },
    'Read failed',
  ],
  [
    'the line was declared by a resource and recorded',
    { kind: 'ready', hop: { ...HOP, origin: 'stored', via: undefined } },
    'Declared by a resource and recorded',
  ],
])('says so when %s', async (_, result, said) => {
  const { ask, answer } = asking();
  render(draw(ask));
  fireEvent.click(trigger());
  answer(result);
  expect(await screen.findByText(said)).toBeDefined();
  expect(document.querySelector('[data-graph-facts="why"]')?.textContent ?? '').not.toContain(
    'Rule',
  );
});

it('keeps the answer for the same line while the picture asks again, and says it is reading for another line', async () => {
  const first = asking();
  const { rerender } = render(draw(first.ask));
  fireEvent.click(trigger());
  first.answer({ kind: 'ready', hop: HOP });
  expect(await screen.findByText('Joined by keys')).toBeDefined();

  const second = asking();
  rerender(draw(second.ask));
  expect(second.ask).toHaveBeenCalledExactlyOnceWith('line-1');
  expect(
    screen.getByText('Joined by keys'),
    'nothing is blanked for a read that says the same',
  ).toBeDefined();
  second.answer({ kind: 'ready', hop: { ...HOP, origin: 'live', via: undefined } });
  expect(await screen.findByText('Read from the connection as it is now')).toBeDefined();

  rerender(draw(second.ask, 'line-2'));
  expect(screen.getByText('Reading…'), 'another line has no answer of the last').toBeDefined();
  expect(screen.queryByText('Read from the connection as it is now')).toBeNull();
});
