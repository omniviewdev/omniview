import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';

import { RowNote } from './RowNote';

describe('the card of a row', () => {
  const card = (
    <RowNote
      state={{ kind: 'status', label: 'Ready', role: 'error' }}
      title={{ kind: 'text', text: `False \u00b7 ${'AVeryLongReason'.repeat(12)}` }}
      meta={undefined}
      note="the valve does not answer"
    />
  );

  it('takes the focus when it comes after its panel and the panel has lost it', () => {
    // The card is its own chunk: the first one of a window is drawn after its panel.
    render(
      <div role="dialog" tabIndex={-1} aria-label="Ready">
        {card}
      </div>,
    );
    expect(document.activeElement).toHaveAttribute('role', 'dialog');
  });

  it('draws a long title as words that wrap, not as one clipped cell', () => {
    const { getByText } = render(card);
    expect(getByText(/AVeryLongReason/).closest('[data-ov-clip]')).toBeNull();
  });
});
