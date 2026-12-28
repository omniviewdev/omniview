import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { fireEvent, render, screen, within } from '@testing-library/react';
import axe from 'axe-core';
import { useState, type ReactElement } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';
import { WizardSteps, type WizardStep, type WizardStepsProps } from './WizardSteps';
import * as examples from './WizardSteps.examples';

const STEPS: readonly WizardStep[] = [
  { id: 'configure', label: 'Configure' },
  { id: 'networking', label: 'Networking' },
  { id: 'security', label: 'Security' },
  { id: 'review', label: 'Review' },
];

const items = () => screen.getAllByRole('listitem');

describe('WizardSteps', () => {
  it('is an ordered list named by its label, the step on screen the current step and those before it done', () => {
    render(<WizardSteps label="Create steps" steps={STEPS} current="security" />);
    const list = screen.getByRole('list', { name: 'Create steps' });
    expect(list.tagName).toBe('OL');
    expect(
      items().map((item) => [
        item.textContent,
        item.getAttribute('aria-current'),
        item.getAttribute('data-ov-state'),
      ]),
    ).toEqual([
      ['Configure, done', null, 'done'],
      ['Networking, done', null, 'done'],
      ['3Security', 'step', 'current'],
      ['4Review', null, 'upcoming'],
    ]);
  });

  it('marks each step with its number, a done one with a check, for the eye only', () => {
    render(<WizardSteps label="Create steps" steps={STEPS} current="networking" />);
    const markers = [...document.querySelectorAll('[data-ov-part="marker"]')];
    expect(markers.every((marker) => marker.getAttribute('aria-hidden') === 'true')).toBe(true);
    expect(markers[0]?.textContent).toBe('');
    expect(markers[0]?.children).toHaveLength(1);
    expect(markers.slice(1).map((marker) => marker.textContent)).toEqual(['2', '3', '4']);
  });

  it('makes the done steps buttons that open them, and no other step, by default', () => {
    const onSelect = vi.fn();
    render(
      <WizardSteps label="Create steps" steps={STEPS} current="security" onSelect={onSelect} />,
    );
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'Configure, done',
      'Networking, done',
    ]);
    const [first] = items();
    if (first === undefined) {
      throw new Error('no step');
    }

    fireEvent.click(within(first).getByRole('button'));
    expect(onSelect).toHaveBeenCalledWith('configure');
  });

  it('keeps the focus on the step a person opened when it becomes the current step', () => {
    function Wizard() {
      const [current, setCurrent] = useState('security');
      return (
        <WizardSteps label="Create steps" steps={STEPS} current={current} onSelect={setCurrent} />
      );
    }

    render(<Wizard />);
    const button = screen.getByRole('button', { name: 'Networking, done' });
    button.focus();
    fireEvent.click(button);
    const networking = items()[1];
    expect(networking?.getAttribute('aria-current')).toBe('step');
    expect(networking?.contains(document.activeElement)).toBe(true);
  });

  it('makes every step but the current one a button when it reaches them all', () => {
    render(
      <WizardSteps
        label="Edit steps"
        steps={STEPS}
        current="networking"
        onSelect={() => undefined}
        reach="all"
      />,
    );
    expect(screen.getAllByRole('button').map((button) => button.textContent)).toEqual([
      'Configure, done',
      '3Security',
      '4Review',
    ]);
  });

  it('has no control without onSelect', () => {
    render(<WizardSteps label="Upgrade steps" steps={STEPS} current="review" reach="all" />);
    expect(screen.queryByRole('button')).toBeNull();
  });
});

describe('WizardSteps props', () => {
  it('pass data attributes through but own the part name and the styling', () => {
    const Loose = WizardSteps as unknown as (props: Record<string, unknown>) => ReactElement;
    render(
      <Loose
        label="Steps"
        steps={STEPS}
        current="review"
        data-testid="probe"
        data-ov-part="overridden"
        className="restyled"
        style={{ width: 1 }}
      />,
    );
    const root = screen.getByTestId('probe');
    expect(root.getAttribute('data-ov-part')).toBe('wizard-steps');
    expect(root.getAttribute('class')).not.toContain('restyled');
    expect(root.hasAttribute('style')).toBe(false);
  });

  it('is typed closed', () => {
    // @ts-expect-error the list needs its name
    const noLabel: WizardStepsProps = { steps: [], current: 'a' };
    // @ts-expect-error the reach is done or all
    const reach: WizardStepsProps = { label: 'a', steps: [], current: 'a', reach: 'next' };
    expect([noLabel, reach]).toHaveLength(2);
  });
});

describe('the WizardSteps examples', () => {
  it('render, and axe finds no violation in any of them', async () => {
    for (const [name, Example] of Object.entries(examples as Record<string, () => ReactElement>)) {
      const { container, unmount } = render(<Example />);
      expect(screen.getAllByRole('list').length, name).toBeGreaterThan(0);
      const result = await axe.run(container, {
        rules: { 'color-contrast': { enabled: false }, region: { enabled: false } },
      });
      expect(
        result.violations.map(
          (violation) =>
            `${violation.id}: ${violation.nodes.map((node) => node.target.join(' ')).join(', ')}`,
        ),
        name,
      ).toEqual([]);
      unmount();
    }
  });
});

const css = await readFile(path.join(import.meta.dirname, 'WizardSteps.module.css'), 'utf8');

describe('the WizardSteps stylesheet', () => {
  it("writes only into the component layer, and fills the current step's marker with the accent", () => {
    expect(cssRules(css).every(({ context }) => context[0] === '@layer ov.components')).toBe(true);
    expect(declarationsOf(css, ".step[data-ov-state='current'] .marker")).toMatchObject({
      'background-color': 'var(--ov-accent)',
      color: 'var(--ov-fg-over-accent)',
    });
    expect(declarationsOf(css, 'button.face:focus-visible')).toMatchObject({
      outline: '2px solid var(--ov-focus-ring)',
    });
    expect(declarationsOf(css, 'span.face:focus-visible')).toMatchObject({
      outline: '2px solid var(--ov-focus-ring)',
    });
  });
});
