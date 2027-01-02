import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { FieldChanges } from './FieldChanges';

const read = () => [...document.querySelectorAll('dd')].map((value) => value.textContent);

describe('FieldChanges', () => {
  it('is a named group of lines that say what was and what will be', () => {
    render(
      <FieldChanges label="What changes" rows={[{ label: 'TTL', before: '300', after: '60' }]} />,
    );
    expect(screen.getByRole('group', { name: 'What changes' })).toBeTruthy();
    expect(read()).toEqual(['was 300, will be 60']);
    expect(document.querySelector('[data-ov-part="before"]')?.textContent).toBe('300');
    expect(document.querySelector('[data-ov-part="after"]')?.textContent).toBe('60');
  });

  it('draws the one side of a thing made or removed alone', () => {
    render(
      <FieldChanges
        label="C"
        rows={[
          { label: 'Made', after: 'a' },
          { label: 'Removed', before: 'b' },
        ]}
      />,
    );
    expect(read()).toEqual(['will be a', 'was b']);
    expect(document.querySelector('svg')).toBeNull();
  });

  it('puts several values one to a line, and says none for a side that holds nothing', () => {
    render(
      <FieldChanges
        label="C"
        rows={[
          { label: 'Values', before: [], after: ['a', 'b'] },
          { label: 'Comment', before: 'x', after: '' },
          { label: 'Nothing' },
        ]}
      />,
    );
    expect(read()).toEqual(['was none, will be a\nb', 'was x, will be none', 'none']);
  });
});
