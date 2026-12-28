import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Rating } from './Rating';

function stars(rating: HTMLElement) {
  return Array.from(rating.querySelectorAll('svg path'), (path) => path.getAttribute('fill'));
}

describe('Rating', () => {
  it('shows the compact outline star and one-decimal score as one noninteractive rating', () => {
    render(<Rating value={4.67} />);
    const rating = screen.getByRole('img', { name: '4.7 out of 5 stars' });
    expect(rating.textContent).toBe('4.7');
    expect(stars(rating)).toEqual(['none']);
    expect(screen.queryByRole('button')).toBeNull();
    expect(rating.tabIndex).toBe(-1);
  });

  it('shows the supplied header count, never a fabricated count', () => {
    const { rerender } = render(<Rating value={4.7} variant="header" count={23} />);
    const rating = screen.getByRole('img', { name: '4.7 out of 5 stars, 23 ratings' });
    expect(rating.textContent).toContain('(23)');
    expect(stars(rating)).toEqual(['currentColor']);
    rerender(<Rating value={4.7} variant="header" count={null} />);
    expect(screen.getByRole('img', { name: '4.7 out of 5 stars' }).textContent).toBe('4.7');
    rerender(<Rating value={4.7} variant="header" count={1_234} />);
    expect(
      screen.getByRole('img', { name: '4.7 out of 5 stars, 1,234 ratings' }).textContent,
    ).toContain('(1.2k)');
    rerender(<Rating value={4.7} variant="header" count={0} />);
    expect(screen.getByRole('img', { name: '4.7 out of 5 stars' }).textContent).toBe('4.7');
  });

  it('draws five whole stars for a review without adding a visible duplicate score', () => {
    render(<Rating value={3} variant="stars" />);
    const rating = screen.getByRole('img', { name: '3 out of 5 stars' });
    expect(rating.textContent).toBe('');
    expect(stars(rating)).toEqual(['currentColor', 'currentColor', 'currentColor', 'none', 'none']);
  });

  it('announces the aggregate value rather than the rounded star count and keeps the actual tally', () => {
    render(<Rating value={4.6} variant="summary" count={1} />);
    const rating = screen.getByRole('img', { name: '4.6 out of 5 stars, 1 rating' });
    expect(rating.firstElementChild?.textContent).toBe('4.6');
    expect(rating.lastElementChild?.textContent).toBe('1 rating');
    expect(stars(rating)).toEqual([
      'currentColor',
      'currentColor',
      'currentColor',
      'currentColor',
      'currentColor',
    ]);
  });

  it.each([null, undefined, Number.NaN, Number.POSITIVE_INFINITY, -1, 0, 5.1])(
    'omits missing and invalid ratings (%s)',
    (value) => {
      const { container } = render(<Rating value={value} count={10} />);
      expect(container.firstChild).toBeNull();
    },
  );
});
