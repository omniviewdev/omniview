import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';
import { StepStrip } from './StepStrip';

describe('StepStrip', () => {
  it('is a named ordered list whose failed step has the error glyph as well as the words', () => {
    render(
      <StepStrip
        label="Steps"
        steps={[
          { name: 'pre-upgrade', count: 1, of: 6, word: 'failed', role: 'error' },
          { name: 'test', count: 3, word: 'not run', role: 'stopped' },
        ]}
      />,
    );
    const [failed, skipped] = within(screen.getByRole('list', { name: 'Steps' })).getAllByRole(
      'listitem',
    );
    expect(failed?.textContent).toBe('1 of 6 failedpre-upgrade');
    // Only the number itself is set large.
    expect(failed?.querySelector('b')?.textContent).toBe('1');
    expect(failed?.querySelector('[data-ov-glyph="status-error"]')).not.toBeNull();
    expect(skipped?.querySelector('[data-ov-glyph="circle-minus"]')).not.toBeNull();
  });
});

describe('the StepStrip stylesheet', () => {
  it('asks a line for its words only, gives the steps even widths up to the step of the mock, and never less than their words', async () => {
    const css = await readFile(path.join(import.meta.dirname, 'StepStrip.module.css'), 'utf8');
    expect(declarationsOf(css, '.item')).toMatchObject({
      flex: '1 1 0%',
      'min-width': 'fit-content',
      'max-width': '136px',
    });
    // What gives way before a step wraps: the room beside the chevron. The words are the floor of a step, so they are its track.
    expect(declarationsOf(css, '.next')).toMatchObject({
      flex: '1000 0 16px',
      'max-width': '24px',
    });
    expect(declarationsOf(css, '.step')['grid-template-columns']).toBe(
      '16px minmax(0, max-content)',
    );
    expect(css).not.toContain('104px,');
  });
});
