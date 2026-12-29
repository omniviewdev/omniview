import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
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
