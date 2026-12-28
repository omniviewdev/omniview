import { fireEvent, render, screen } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it } from 'vitest';
import { examples } from '../../examples';
import { FLOW_KINDS, SAMPLE_NOUNS, nodeFormsGraph } from './exampleGraphs';
import { GraphCanvas } from './GraphCanvas';
import { Fifty } from './GraphCanvas.examples';

// Every example of the graph parts under axe-core in jsdom. jsdom has no layout, so colour contrast and the rules that need it are off here. The large graphs are drawn when asked for, so by default they are a button; the
// fifty-node one is drawn here too, since a larger one is the same structure and takes long to build in jsdom.
const RULES = { 'color-contrast': { enabled: false }, region: { enabled: false } };
const violationsIn = async (container: HTMLElement): Promise<string[]> => {
  const result = await axe.run(container, { rules: RULES });
  return result.violations.map(
    (violation) =>
      `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
  );
};

describe('the graph parts, by axe-core', () => {
  for (const [name, Example] of Object.entries(examples.GraphCanvas ?? {})) {
    it(`GraphCanvas/${name} has no violation`, async () => {
      const { container } = render(<Example />);
      expect(await violationsIn(container)).toEqual([]);
    });
  }

  it('GraphCanvas/Fifty has no violation once it is drawn', async () => {
    const { container } = render(<Fifty />);
    fireEvent.click(screen.getByRole('button', { name: 'Draw 50 nodes' }));
    expect(await violationsIn(container)).toEqual([]);
  });

  it('draws the flow forms and opens their original rows without accessibility violations', async () => {
    const { container } = render(
      <GraphCanvas
        {...nodeFormsGraph()}
        state="ready"
        label="Node forms"
        layout="flow"
        kinds={FLOW_KINDS}
        nouns={SAMPLE_NOUNS}
        viewport={{ x: 0, y: 0, k: 1 }}
        onSelect={() => undefined}
      />,
    );
    const docked = screen.getByRole('button', { name: /^\d+ resources? docked$/i });
    expect(await violationsIn(container)).toEqual([]);

    fireEvent.click(docked);
    expect(document.activeElement?.closest('table')).toBe(screen.getByRole('table'));
    expect(await violationsIn(container)).toEqual([]);
  });
});
