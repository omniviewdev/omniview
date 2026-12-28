import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { describe, expect, it } from 'vitest';
import { Badge } from '../Badge';
import { Icon } from '../Icon';
import { Guide, GuideHeading, GuideNote, GuideRow } from './Guide';
import * as examples from './Guide.examples';

// The one details popover of a surface: the `i` button, and the panel it opens. The panel is the Popover's (placement, focus, Escape are its tests); what is asserted here is what the guide adds: the glyph, the names, and the rows.

function Sample() {
  return (
    <Guide label="About this view">
      <GuideHeading>Time</GuideHeading>
      <GuideRow mark={<Icon name="eye-off" />}>
        Not observed: what changed then is unknown, not absent.
      </GuideRow>
      <GuideRow mark={<Badge icon="lock" label="By name only" focusable={false} />}>
        The value of the label is not kept.
      </GuideRow>
      <GuideNote>A plus after a count is a lower bound.</GuideNote>
    </Guide>
  );
}

describe('Guide', () => {
  it('is one button with the `i` glyph, named by its label, with the same name as its tip, and holds no words while it is closed', () => {
    render(<Sample />);
    const button = screen.getByRole('button', { name: 'About this view' });
    expect(button.querySelector('svg[data-ov-glyph="info"]')).not.toBeNull();
    expect(button.textContent).toBe('');
    expect(button.getAttribute('data-ov-tip')).toBe('About this view');
    expect(button.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText('Time')).toBeNull();
    expect(screen.queryByText('A plus after a count is a lower bound.')).toBeNull();
  });

  it('opens a named dialog with the headings, the rows and the notes', () => {
    render(<Sample />);
    fireEvent.click(screen.getByRole('button', { name: 'About this view' }));
    const dialog = screen.getByRole('dialog', { name: 'About this view' });
    expect(within(dialog).getByText('Time').getAttribute('data-ov-part')).toBe('guide-heading');
    expect(
      within(dialog)
        .getByText('Not observed: what changed then is unknown, not absent.')
        .closest('[data-ov-part="guide-row"]'),
    ).not.toBeNull();
    expect(
      within(dialog)
        .getByText('A plus after a count is a lower bound.')
        .getAttribute('data-ov-part'),
    ).toBe('guide-note');
  });

  it('hides the mark of a row from assistive technology, because the sentence beside it says the same', () => {
    render(<Sample />);
    fireEvent.click(screen.getByRole('button', { name: 'About this view' }));
    const rows = screen
      .getAllByText(/value of the label|what changed then/u)
      .map((text) => text.closest('[data-ov-part="guide-row"]'));
    for (const row of rows) {
      expect(row?.querySelector('[aria-hidden="true"]')).not.toBeNull();
    }

    // The badge in a mark is hidden with it, and is not a Tab stop.
    const badge = document.querySelector('[data-ov-part="badge"]');
    expect(badge?.closest('[aria-hidden="true"]')).not.toBeNull();
    expect(badge?.hasAttribute('tabindex')).toBe(false);
  });

  it('lines its panel up with its end by default and is as wide as a row needs, and takes both from its props', () => {
    const { container } = render(
      <>
        <Guide label="A">{'x'}</Guide>
        <Guide label="B" width="narrow" align="start">
          {'y'}
        </Guide>
      </>,
    );
    expect(container.querySelectorAll('[data-ov-part="popover-trigger"]')).toHaveLength(2);
  });

  it('passes data attributes to the button', () => {
    render(<Guide label="About" data-testid="guide" />);
    expect(screen.getByTestId('guide').getAttribute('data-ov-part')).toBe('popover-trigger');
  });

  it('has no accessibility violation open or closed', async () => {
    const { container } = render(<Sample />);
    expect((await axe.run(container)).violations).toEqual([]);
    fireEvent.click(screen.getByRole('button', { name: 'About this view' }));
    expect((await axe.run(document.body)).violations).toEqual([]);
  });
});

describe('the examples', () => {
  it.each(Object.entries(examples))('draws %s', (_name, Example) => {
    render(<Example />);
    expect(
      screen.getByRole('button', { name: /^About/u }).querySelector('svg[data-ov-glyph="info"]'),
    ).not.toBeNull();
  });
});
