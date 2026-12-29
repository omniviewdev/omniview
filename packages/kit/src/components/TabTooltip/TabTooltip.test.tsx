import { render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import type { ComponentType, ReactElement } from 'react';
import { describe, expect, it } from 'vitest';
import type { TileVisual } from '../KindTile';
import { VisualSourceProvider, type VisualSource } from '../ResourceGlyph';
import { rootWrites } from '../../../scripts/rootWrites.ts';
import { TabTooltip, type TabTooltipProps } from './TabTooltip';
import * as examples from './TabTooltip.examples';

const rowsOf = (container: HTMLElement) =>
  [...container.querySelectorAll('dt')].map((term) => [
    term.textContent,
    term.nextElementSibling?.textContent?.replace(/\s+/g, ' ').trim(),
  ]);

describe('TabTooltip', () => {
  it('draws the head, the plugin, the facts and nothing it was not given', () => {
    const { container } = render(<TabTooltip title="orders-api · Worker" />);
    const root = container.firstElementChild as HTMLElement;
    expect(root).toHaveProperty('dataset.ovPart', 'tab-tooltip');
    expect(root.textContent).toBe('orders-api · Worker');
    expect(container.querySelector('dl')).toBeNull();
    expect(container.querySelector('[data-ov-part="plugin"]')).toBeNull();
    expect(container.querySelector('p')).toBeNull();
  });

  it("puts the facts in one order whatever the order of the props: the connection, the caller's own, the path, the states", () => {
    const { container } = render(
      <TabTooltip
        title="orders-api · Worker"
        status={[{ role: 'healthy', label: 'Connected' }]}
        path={['Workers', 'orders-api']}
        rows={[{ label: 'Group', value: 'checkout' }]}
        connection={{ name: 'north-yard', visual: 'conn:acme/north' }}
        statusLabel="State"
      />,
    );
    expect(rowsOf(container)).toEqual([
      ['Connection', 'north-yard'],
      ['Group', 'checkout'],
      ['Path', 'Workersorders-api'],
      ['State', 'Connected'],
    ]);
  });

  it('draws the plugin as its icon and its name, the generic glyph for an icon the registry has not, and no line for a plugin with no name', () => {
    const { container, rerender } = render(
      <TabTooltip title="x" plugin={{ name: 'Acme', icon: 'blocks', tone: 'orange' }} />,
    );
    const line = container.querySelector<HTMLElement>('[data-ov-part="plugin"]')!;
    expect(line.textContent).toBe('Acme');
    expect(
      line.querySelector('[data-ov-tone="orange"]')?.querySelector('[data-ov-glyph]'),
    ).toHaveProperty('dataset.ovGlyph', 'blocks');
    rerender(<TabTooltip title="x" plugin={{ name: 'Acme', icon: 'no-such-glyph' }} />);
    expect(container.querySelector('[data-ov-part="plugin"] [data-ov-glyph]')).toHaveProperty(
      'dataset.ovGlyph',
      'package',
    );
    rerender(<TabTooltip title="x" plugin={{ name: 'Acme' }} />);
    expect(container.querySelector('[data-ov-part="plugin"] [data-ov-glyph]')).toHaveProperty(
      'dataset.ovGlyph',
      'package',
    );
    rerender(<TabTooltip title="x" plugin={{ name: '', icon: 'blocks' }} />);
    expect(container.querySelector('[data-ov-part="plugin"]')).toBeNull();
  });

  it('draws the mark of the brand the plugin is the product of in place of its glyph, and the glyph for a brand the kit has no mark for', () => {
    const { container, rerender } = render(
      <TabTooltip
        title="x"
        plugin={{ name: 'PostgreSQL', icon: 'package', brand: 'postgresql' }}
      />,
    );
    expect(
      container.querySelector('[data-ov-part="plugin"] [data-ov-brand="postgresql"]'),
    ).not.toBeNull();
    expect(container.querySelector('[data-ov-part="plugin"] [data-ov-glyph]')).toBeNull();
    rerender(
      <TabTooltip
        title="x"
        plugin={{ name: 'Unlisted', icon: 'package', brand: 'unlisted-brand' }}
      />,
    );
    expect(container.querySelector('[data-ov-part="plugin"] [data-ov-glyph]')).toHaveProperty(
      'dataset.ovGlyph',
      'package',
    );
  });

  it('draws a connection by its name and says no row for one that has none: a key is never drawn', () => {
    const { container, rerender } = render(
      <TabTooltip title="x" connection={{ name: 'north-yard', visual: 'conn:acme/north' }} />,
    );
    expect(rowsOf(container)).toEqual([['Connection', 'north-yard']]);
    rerender(<TabTooltip title="x" connection={{ name: '', visual: 'conn:acme/north' }} />);
    expect(container.querySelector('dl')).toBeNull();
  });

  it('draws the server glyph for a connection that is given no key', () => {
    const { container } = render(<TabTooltip title="x" connection={{ name: 'north-yard' }} />);
    expect(container.querySelector('dd [data-ov-glyph]')?.getAttribute('data-ov-glyph')).toBe(
      'server',
    );
    expect(container.querySelector('[data-ov-part="avatar"]')).toBeNull();
  });

  it("draws the connection's tile as the window's visual store has it", () => {
    const visuals: Readonly<Record<string, TileVisual | undefined>> = {
      'conn:acme/n': { letters: 'NY', tone: 'teal' },
    };
    const source: VisualSource = { get: (key) => visuals[key], subscribe: () => () => undefined };
    const { container, rerender } = render(
      <VisualSourceProvider source={source}>
        <TabTooltip title="x" connection={{ name: 'north-yard', visual: 'conn:acme/n' }} />
      </VisualSourceProvider>,
    );
    const letters = () =>
      container.querySelector('dd [data-ov-letters]')?.getAttribute('data-ov-letters');
    expect(letters()).toBe('NY');
    rerender(
      <VisualSourceProvider source={source}>
        <TabTooltip title="x" connection={{ name: 'north-yard', visual: 'conn:acme/other' }} />
      </VisualSourceProvider>,
    );
    expect(letters()).toBe('N');
  });

  it('draws the path as an ordered list of its crumbs and nothing else: the chevrons are paint', () => {
    const { container } = render(<TabTooltip title="x" path={['A', 'B', 'B']} />);
    const list = container.querySelector('ol')!;
    expect([...list.children].map((crumb) => [crumb.tagName, crumb.textContent])).toEqual([
      ['LI', 'A'],
      ['LI', 'B'],
      ['LI', 'B'],
    ]);
    expect(list.textContent).not.toContain('›');
    const { container: none } = render(<TabTooltip title="x" path={[]} />);
    expect(none.querySelector('ol')).toBeNull();
  });

  it("draws each state as its role's glyph and its word, so a state is never colour alone", () => {
    const { container } = render(
      <TabTooltip
        title="x"
        status={[
          { role: 'healthy', label: 'Connected' },
          { role: 'attention', label: 'Needs attention' },
        ]}
      />,
    );
    const states = [...container.querySelectorAll('[data-ov-role]')];
    expect(states.map((state) => [state.getAttribute('data-ov-role'), state.textContent])).toEqual([
      ['healthy', 'Connected'],
      ['attention', 'Needs attention'],
    ]);
    for (const state of states) {
      expect(state.querySelector('[data-ov-glyph]')).not.toBeNull();
    }

    expect(rowsOf(container)).toEqual([['Status', 'ConnectedNeeds attention']]);
  });

  it('draws the glyph, the subject, the note and the buttons it is given, each in its place', () => {
    render(
      <TabTooltip
        title="Logs"
        glyph={<svg data-testid="glyph" />}
        subject={<a href="#/x">Worker orders-api</a>}
        note="The connection closed."
      >
        <button type="button">Open worker</button>
      </TabTooltip>,
    );
    const head = screen.getByText('Logs').parentElement!;
    expect(within(head).getByTestId('glyph')).toBeDefined();
    expect(screen.getByRole('link', { name: 'Worker orders-api' })).toBeDefined();
    expect(screen.getByText('The connection closed.').tagName).toBe('P');
    expect(
      screen.getByRole('button', { name: 'Open worker' }).parentElement?.hasAttribute('class'),
    ).toBe(true);
  });

  it('has no tab stop and no role of its own, and nothing in it is a control the caller did not give it', () => {
    const { container } = render(
      <TabTooltip
        title="x"
        plugin={{ name: 'Acme' }}
        connection={{ name: 'north', visual: 'conn:acme/north' }}
        path={['A', 'B']}
        status={[{ role: 'info', label: 'Pinned' }]}
      />,
    );
    expect(container.querySelector('a[href], button, [tabindex]')).toBeNull();
    for (const element of container.querySelectorAll('*')) {
      for (const attribute of ['tabindex', 'title', 'style']) {
        expect(element.hasAttribute(attribute), `${element.tagName} ${attribute}`).toBe(false);
      }
    }
  });

  it('passes data-* attributes through and nothing else', () => {
    const Loose = TabTooltip as unknown as ComponentType<Record<string, unknown>>;
    const loose: Record<string, unknown> = {
      title: 'x',
      'data-testid': 'probe',
      className: 'restyled',
      style: { color: 'red' },
      id: 'x',
      role: 'dialog',
    };
    render(<Loose {...loose} />);
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('class')).not.toContain('restyled');
    for (const attribute of ['style', 'id', 'role']) {
      expect(root.hasAttribute(attribute), attribute).toBe(false);
    }
  });

  it('has closed props: a title, and no className, no style', () => {
    // Types only: these are never rendered.
    const accepted: TabTooltipProps[] = [
      { title: 'x' },
      {
        title: 'x',
        plugin: { name: 'Acme', icon: 'blocks', tone: 'teal' },
        connection: { name: 'n', visual: 'conn:a/n' },
        path: ['A'],
        status: [{ role: 'error', label: 'Failed' }],
      },
    ];
    // @ts-expect-error a title is required
    const untitled: TabTooltipProps = {};
    // @ts-expect-error className is not a prop of a kit part
    const withClass: TabTooltipProps = { title: 'x', className: 'x' };
    // @ts-expect-error style is not a prop of a kit part
    const withStyle: TabTooltipProps = { title: 'x', style: { color: 'red' } };
    // @ts-expect-error a hue of the closed set
    const oddHue: TabTooltipProps = { title: 'x', plugin: { name: 'Acme', tone: 'mauve' } };
    // @ts-expect-error a role of the closed table of seven
    const oddRole: TabTooltipProps = { title: 'x', status: [{ role: 'fine', label: 'Fine' }] };
    expect([accepted, untitled, withClass, withStyle, oddHue, oddRole]).toHaveLength(6);
  });

  it('writes nothing to the document root: no attribute, no style, no custom property', () => {
    const root = document.documentElement;
    const before = root.getAttribute('style');
    const writes = rootWrites(() => {
      const { rerender } = render(
        <TabTooltip title="x" connection={{ name: 'north', visual: 'conn:acme/north' }} />,
      );
      rerender(<TabTooltip title="y" plugin={{ name: 'Acme' }} path={['A']} />);
    });
    expect(writes).toEqual([]);
    expect(root.getAttribute('style')).toBe(before);
    expect([...root.style].filter((property) => property.startsWith('--'))).toEqual([]);
  });
});

describe('TabTooltip examples', () => {
  const WORDS: Readonly<Record<string, readonly string[]>> = {
    Page: [
      'orders-api · Worker',
      'Acme',
      'Connection',
      'north-yard',
      'Path',
      'Workers',
      'orders-api',
      'Status',
      'Connected',
      'Unsaved changes',
    ],
    HostPage: ['Plugins', 'Status', 'Pinned'],
    NoConnection: ['Acme', 'Path', 'Connections'],
    LongNames: ['Connection', 'Path', 'Workers'],
    Session: [
      'Logs',
      'Worker orders-api',
      'Acme',
      'Connection',
      'Group',
      'State',
      'Streaming',
      'The connection closed before the first line arrived.',
      'Open worker',
      'Stop',
    ],
  };

  it('has a row for every example, and an example for every row', () => {
    expect(Object.keys(examples).sort()).toEqual(Object.keys(WORDS).sort());
  });

  for (const [name, words] of Object.entries(WORDS)) {
    const Example = (examples as Record<string, () => ReactElement>)[name];
    it(`${name}: says what it is about, and no rule of accessibility is broken`, async () => {
      expect(Example).toBeDefined();
      if (Example === undefined) {
        return;
      }

      const { container } = render(<Example />);
      const text = container.textContent;
      for (const word of words) {
        expect(text, word).toContain(word);
      }

      const result = await axe.run(container, { rules: { 'color-contrast': { enabled: false } } });
      expect(
        result.violations.map(
          (violation) => `${violation.id}: ${violation.nodes.map((node) => node.html).join(' | ')}`,
        ),
      ).toEqual([]);
    });
  }
});
