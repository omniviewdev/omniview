import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { TabPanel, Tabs } from '../Tabs';
import { ViewFrame } from './ViewFrame';

describe('ViewFrame', () => {
  it('keeps the header outside the one scroll region and the content inside it', () => {
    render(<ViewFrame label="Settings" header={<h1>Title</h1>}><p>Body</p></ViewFrame>);
    const body = screen.getByRole('region', { name: 'Settings' });
    expect(body.contains(screen.getByText('Body'))).toBe(true);
    expect(body.contains(screen.getByRole('heading', { name: 'Title' }))).toBe(false);
    expect(body.getAttribute('tabindex')).toBe('0');
  });

  it('keeps the strip outside the scroll region and leaves the tab stop to the panel', () => {
    render(
      <ViewFrame label="Sections" header={<h1>Title</h1>} tabs={<Tabs id="t" label="Sections" tabs={[{ id: 'a', label: 'A' }]} selected="a" onSelect={() => undefined} />}>
        <TabPanel id="t" selected="a">Panel</TabPanel>
      </ViewFrame>,
    );
    const panel = screen.getByRole('tabpanel');
    const body = panel.parentElement;
    expect(body?.getAttribute('data-ov-part')).toBe('view-frame-body');
    expect(body?.contains(screen.getByRole('tablist'))).toBe(false);
    expect(body?.hasAttribute('tabindex')).toBe(false);
    expect(body?.getAttribute('role')).toBe('region');
  });

  it('marks a body that owns its scrolling and does not make it a stop of its own', () => {
    render(<ViewFrame label="Items" fill><p>Table</p></ViewFrame>);
    const body = screen.getByRole('region', { name: 'Items' });
    expect(body.hasAttribute('data-ov-fill')).toBe(true);
    expect(body?.hasAttribute('tabindex')).toBe(false);
  });

  it('passes data-* through and draws no chrome rows that were not given', () => {
    const { container } = render(<ViewFrame label="Items" data-testid="frame">x</ViewFrame>);
    expect(screen.getByTestId('frame')).toBe(container.firstElementChild);
    expect(container.querySelector('[data-ov-part="view-frame-header"]')).toBeNull();
    expect(container.querySelector('[data-ov-part="view-frame-tabs"]')).toBeNull();
  });

  it('scrolls the region back to its start when the reset key changes, and only then', () => {
    const { rerender } = render(<ViewFrame label="Items" resetKey="a">x</ViewFrame>);
    const body = screen.getByRole('region', { name: 'Items' });
    body.scrollTop = 40;
    rerender(<ViewFrame label="Items" resetKey="a">y</ViewFrame>);
    expect(body.scrollTop).toBe(40);
    rerender(<ViewFrame label="Items" resetKey="b">y</ViewFrame>);
    expect(body.scrollTop).toBe(0);
  });
});
