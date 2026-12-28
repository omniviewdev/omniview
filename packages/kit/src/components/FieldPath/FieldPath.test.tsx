import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { FieldPath } from './FieldPath';

describe('FieldPath', () => {
  it('reads every path whole and says how many more there are', () => {
    const { container } = render(<FieldPath path="a.b[c]" more={['a.d']} />);
    expect(container.querySelector('[data-ov-tip]')?.getAttribute('data-ov-tip')).toBe(
      'a.b[c]\na.d',
    );
    const spoken = [...container.querySelectorAll('[data-ov-full] > :not([aria-hidden])')];
    expect(spoken.map((node) => node.textContent)).toEqual(['a.b[c]\na.d']);
    expect(container.textContent).toContain('+1');
    expect(container.textContent).toContain('1 more');
  });
});
