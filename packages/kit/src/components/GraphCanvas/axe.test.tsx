import { render } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it } from 'vitest';
import { examples } from '../../examples';

// Every example of the graph parts under axe-core in jsdom. jsdom has no layout, so colour contrast and the rules that need it are off here. The two large graphs are the same structure as the fifty-node one and take long to
// build in jsdom, so they are left out.
const LEFT_OUT: Readonly<Record<string, true>> = { ThreeHundred: true, Thousand: true };

describe('the graph parts, by axe-core', () => {
  for (const [name, Example] of Object.entries(examples.GraphCanvas ?? {})) {
    if (name in LEFT_OUT) {
      continue;
    }

    it(`GraphCanvas/${name} has no violation`, async () => {
      const { container } = render(<Example />);
      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
      expect(result.violations.map((violation) => `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`)).toEqual([]);
    });
  }
});
