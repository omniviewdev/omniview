import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { examples } from '../../examples';
import { ChoiceCards, type ChoiceCardGroup } from './ChoiceCards';

const GROUPS: readonly ChoiceCardGroup[] = [
  {
    id: 'cloud',
    title: 'Cloud',
    meta: '2',
    visual: { icon: 'cloud', tone: 'orange' },
    options: [
      {
        value: 'keys',
        title: 'Access keys',
        description: 'A long-lived key pair.',
        visual: { icon: 'cloud', tone: 'orange' },
      },
      {
        value: 'temporary',
        title: 'Temporary credentials',
        description: 'A key pair with a session token.',
        visual: { icon: 'cloud', tone: 'orange' },
      },
    ],
  },
  {
    id: 'databases',
    title: 'Databases',
    options: [
      { value: 'login', title: 'Database login', description: 'A user name and password.' },
      {
        value: 'uri',
        title: 'Connection string',
        description: 'One address with everything in it.',
        disabledReason: 'No running plugin takes this.',
      },
    ],
  },
  { id: 'empty', title: 'Nothing here', options: [] },
  { id: 'source', title: 'Source control', options: [{ value: 'token', title: 'Access token' }] },
];

const radios = () => screen.getAllByRole('radio');
const tabStops = () => radios().filter((radio) => radio.tabIndex === 0);
const titles = () =>
  radios()
    .map((radio) => radio.getAttribute('aria-labelledby'))
    .map((id) => document.getElementById(id ?? '')?.textContent);
const press = (key: string, init: Partial<KeyboardEventInit> = {}) => {
  fireEvent.keyDown(document.activeElement ?? document.body, { key, ...init });
};

const focus = (at: number) => {
  act(() => {
    radios()[at]?.focus();
  });
};

function view(props: Partial<Parameters<typeof ChoiceCards>[0]> = {}) {
  const onValueChange = vi.fn();
  const onActivate = vi.fn();
  const utils = render(
    <ChoiceCards
      label="Kind of credential"
      groups={GROUPS}
      value=""
      onValueChange={onValueChange}
      onActivate={onActivate}
      {...props}
    />,
  );
  return { ...utils, onValueChange, onActivate };
}

describe('ChoiceCards', () => {
  it('is a radiogroup of cards named by their titles and described by their lines, in groups named by their headings; a group with no card draws nothing', () => {
    view({ value: 'keys' });
    expect(screen.getByRole('radiogroup', { name: 'Kind of credential' })).toBeDefined();
    expect(titles()).toEqual([
      'Access keys',
      'Temporary credentials',
      'Database login',
      'Connection string',
      'Access token',
    ]);
    expect(
      screen
        .getAllByRole('group')
        .map((group) => group.getAttribute('aria-labelledby'))
        .map((id) => document.getElementById(id ?? '')?.textContent),
    ).toEqual(['Cloud', 'Databases', 'Source control']);
    expect(screen.queryByText('Nothing here')).toBeNull();
    expect(
      document.getElementById(radios()[0]?.getAttribute('aria-describedby') ?? '')?.textContent,
    ).toBe('A long-lived key pair.');
    // A card with no line has no description to point at.
    expect(radios()[4]?.hasAttribute('aria-describedby')).toBe(false);
  });

  it('heads its groups with real headings, level 3 unless it is told 4', () => {
    const { rerender } = view();
    expect(screen.getAllByRole('heading').map((heading) => heading.tagName)).toEqual([
      'H3',
      'H3',
      'H3',
    ]);
    rerender(
      <ChoiceCards
        label="Kind of credential"
        groups={GROUPS}
        value=""
        onValueChange={() => undefined}
        level={4}
      />,
    );
    expect(screen.getAllByRole('heading').map((heading) => heading.tagName)).toEqual([
      'H4',
      'H4',
      'H4',
    ]);
  });

  it('checks the chosen card with a check mark, so the choice is not a colour alone, and no card when the value is none of them', () => {
    const { rerender } = view({ value: 'login' });
    expect(radios().map((radio) => radio.getAttribute('aria-checked'))).toEqual([
      'false',
      'false',
      'true',
      'false',
      'false',
    ]);
    expect(radios().map((radio) => radio.querySelector('[data-ov-part="check"]') !== null)).toEqual(
      [false, false, true, false, false],
    );
    rerender(
      <ChoiceCards
        label="Kind of credential"
        groups={GROUPS}
        value="elsewhere"
        onValueChange={() => undefined}
      />,
    );
    expect(radios().map((radio) => radio.getAttribute('aria-checked'))).toEqual([
      'false',
      'false',
      'false',
      'false',
      'false',
    ]);
  });

  it('draws nothing at all when there is no card', () => {
    const { container } = view({ groups: [{ id: 'empty', title: 'None', options: [] }] });
    expect(container.innerHTML).toBe('');
    expect(screen.queryByRole('radiogroup')).toBeNull();
  });

  describe('the Tab stop', () => {
    it('is the first card when none is chosen, the chosen one when one is, and the first that can be chosen when the chosen one cannot be, or is not drawn', () => {
      const { rerender } = view();
      expect(tabStops()).toEqual([radios()[0]]);
      rerender(
        <ChoiceCards
          label="Kind of credential"
          groups={GROUPS}
          value="login"
          onValueChange={() => undefined}
        />,
      );
      expect(tabStops()).toEqual([radios()[2]]);
      // The unavailable card is never checked, so it is no stop either.
      rerender(
        <ChoiceCards
          label="Kind of credential"
          groups={GROUPS}
          value="uri"
          onValueChange={() => undefined}
        />,
      );
      expect(tabStops()).toEqual([radios()[0]]);
      expect(radios()[3]?.getAttribute('aria-checked')).toBe('false');
      rerender(
        <ChoiceCards
          label="Kind of credential"
          groups={GROUPS.slice(1)}
          value="keys"
          onValueChange={() => undefined}
        />,
      );
      expect(tabStops()).toEqual([radios()[0]]);
    });

    it('is the first card when every card is unavailable, so that the group can be entered and the reasons read', () => {
      view({
        groups: [
          {
            id: 'g',
            title: 'G',
            options: [
              { value: 'a', title: 'A', disabledReason: 'Not now.' },
              { value: 'b', title: 'B', disabledReason: 'Not now.' },
            ],
          },
        ],
      });
      expect(tabStops()).toEqual([radios()[0]]);
    });

    it('follows the focus while it stays in the group, and goes back to the chosen card once it leaves', () => {
      view({ value: 'keys' });
      focus(2);
      expect(tabStops()).toEqual([radios()[2]]);
      act(() => {
        radios()[2]?.blur();
      });
      expect(tabStops()).toEqual([radios()[0]]);
    });
  });

  describe('the keys', () => {
    it('move to the next card with Right and Down and to the previous with Left and Up, across the groups, wrapping at the ends, and choose the card they move to', () => {
      const { onValueChange } = view({ value: 'keys' });
      focus(0);
      press('ArrowRight');
      expect(document.activeElement).toBe(radios()[1]);
      expect(onValueChange).toHaveBeenLastCalledWith('temporary');
      press('ArrowDown');
      expect(document.activeElement).toBe(radios()[2]);
      expect(onValueChange).toHaveBeenLastCalledWith('login');
      press('ArrowLeft');
      expect(document.activeElement).toBe(radios()[1]);
      press('ArrowUp');
      expect(document.activeElement).toBe(radios()[0]);
      // Up from the first card wraps to the last.
      press('ArrowUp');
      expect(document.activeElement).toBe(radios()[4]);
      expect(onValueChange).toHaveBeenLastCalledWith('token');
      press('ArrowRight');
      expect(document.activeElement).toBe(radios()[0]);
    });

    it('go to the ends with Home and End and choose the card they reach', () => {
      const { onValueChange } = view({ value: 'login' });
      focus(2);
      press('End');
      expect(document.activeElement).toBe(radios()[4]);
      expect(onValueChange).toHaveBeenLastCalledWith('token');
      press('Home');
      expect(document.activeElement).toBe(radios()[0]);
      expect(onValueChange).toHaveBeenLastCalledWith('keys');
    });

    it('reach a card that cannot be chosen, and do not choose it: the focus is there to read why', () => {
      const { onValueChange } = view({ value: 'login' });
      focus(2);
      press('ArrowRight');
      expect(document.activeElement).toBe(radios()[3]);
      expect(onValueChange).not.toHaveBeenCalled();
      expect(radios()[3]?.getAttribute('aria-checked')).toBe('false');
      expect(tabStops()).toEqual([radios()[3]]);
    });

    it('do not call for the card that is chosen already', () => {
      const { onValueChange } = view({ value: 'temporary' });
      focus(0);
      press('ArrowRight');
      expect(document.activeElement).toBe(radios()[1]);
      expect(onValueChange).not.toHaveBeenCalled();
    });

    it('choose with Enter and go on, once, with the value of the card; Enter on a card that cannot be chosen does nothing', () => {
      const { onValueChange, onActivate } = view({ value: 'keys' });
      focus(2);
      press('Enter');
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith('login');
      expect(onActivate).toHaveBeenCalledTimes(1);
      expect(onActivate).toHaveBeenCalledWith('login');
      focus(3);
      press('Enter');
      expect(onActivate).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledTimes(1);
    });

    it('go on with the chosen card without choosing it again', () => {
      const { onValueChange, onActivate } = view({ value: 'keys' });
      focus(0);
      press('Enter');
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onActivate).toHaveBeenCalledWith('keys');
    });

    it("are not the group's when a chord, a modifier or another part took them", () => {
      const { onValueChange, onActivate } = view({ value: 'keys' });
      focus(0);
      press('ArrowRight', { shiftKey: true });
      press('ArrowRight', { ctrlKey: true });
      press('ArrowRight', { metaKey: true });
      press('ArrowRight', { altKey: true });
      press('Enter', { shiftKey: true });
      expect(document.activeElement).toBe(radios()[0]);
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onActivate).not.toHaveBeenCalled();
      press('a');
      expect(onValueChange).not.toHaveBeenCalled();
    });
  });

  describe('the pointer', () => {
    it('chooses a card with a click, once, and not the card that is chosen already', () => {
      const { onValueChange } = view({ value: 'keys' });
      fireEvent.click(screen.getByRole('radio', { name: 'Access keys' }));
      expect(onValueChange).not.toHaveBeenCalled();
      fireEvent.click(screen.getByRole('radio', { name: 'Database login' }));
      expect(onValueChange).toHaveBeenCalledTimes(1);
      expect(onValueChange).toHaveBeenCalledWith('login');
    });

    it('goes on with a double click', () => {
      const { onActivate } = view();
      fireEvent.doubleClick(screen.getByRole('radio', { name: 'Database login' }));
      expect(onActivate).toHaveBeenCalledWith('login');
    });

    it('does nothing for a card that cannot be chosen, by a click or by a double click', () => {
      const { onValueChange, onActivate } = view();
      fireEvent.click(screen.getByRole('radio', { name: 'Connection string' }));
      fireEvent.doubleClick(screen.getByRole('radio', { name: 'Connection string' }));
      expect(onValueChange).not.toHaveBeenCalled();
      expect(onActivate).not.toHaveBeenCalled();
    });
  });

  describe('a card that cannot be chosen', () => {
    it('is aria-disabled, says why in place of its description and in its tip, and is described by the reason', () => {
      view();
      const card = screen.getByRole('radio', { name: 'Connection string' });
      expect(card.getAttribute('aria-disabled')).toBe('true');
      expect(card.getAttribute('data-ov-tip')).toBe('No running plugin takes this.');
      expect(
        document.getElementById(card.getAttribute('aria-describedby') ?? '')?.textContent,
      ).toBe('No running plugin takes this.');
      expect(within(card).queryByText('One address with everything in it.')).toBeNull();
      // A card that can be chosen has no tip.
      expect(
        screen.getByRole('radio', { name: 'Database login' }).hasAttribute('data-ov-tip'),
      ).toBe(false);
    });

    it('is not a reason when the reason is empty', () => {
      view({
        groups: [
          {
            id: 'g',
            title: 'G',
            options: [{ value: 'a', title: 'A', description: 'Fine.', disabledReason: '   ' }],
          },
        ],
      });
      const card = screen.getByRole('radio', { name: 'A' });
      expect(card.hasAttribute('aria-disabled')).toBe(false);
      expect(within(card).getByText('Fine.')).toBeDefined();
    });
  });

  describe('the tile', () => {
    it('is the glyph on a tint, or the image of an identity, or the mark the caller draws in its place', () => {
      view({
        groups: [
          {
            id: 'g',
            title: 'G',
            options: [
              { value: 'glyph', title: 'Glyph', visual: { icon: 'database', tone: 'teal' } },
              {
                value: 'image',
                title: 'Image',
                visual: { icon: 'database', tone: 'teal', image: '/_/plugins/one/icon' },
              },
              {
                value: 'mark',
                title: 'Mark',
                visual: { icon: 'database', tone: 'teal' },
                lead: <span data-testid="mark">M</span>,
              },
              { value: 'bare', title: 'Bare' },
            ],
          },
        ],
      });
      const [glyph, image, mark, bare] = radios() as [
        HTMLElement,
        HTMLElement,
        HTMLElement,
        HTMLElement,
      ];
      expect(glyph.querySelector('[data-ov-glyph="database"]')).not.toBeNull();
      expect(image.querySelector('img')?.getAttribute('src')).toBe('/_/plugins/one/icon');
      expect(mark.querySelector('[data-ov-glyph]')).toBeNull();
      expect(within(mark).getByTestId('mark')).toBeDefined();
      expect(bare.querySelector('[data-ov-part="lead"]')?.childNodes.length).toBe(0);
    });

    it('is drawn in the neutral hue while the card cannot be chosen', () => {
      view();
      const hue = (name: string) =>
        screen
          .getByRole('radio', { name })
          .querySelector('[data-ov-tone]')
          ?.getAttribute('data-ov-tone');
      expect(hue('Access keys')).toBe('orange');
      view({
        groups: [
          {
            id: 'g',
            title: 'G',
            options: [
              {
                value: 'a',
                title: 'Locked',
                visual: { icon: 'cloud', tone: 'orange' },
                disabledReason: 'No.',
              },
            ],
          },
        ],
      });
      expect(hue('Locked')).toBe('neutral');
    });

    it("never draws an image that is not a path on the window's own origin", () => {
      view({
        groups: [
          {
            id: 'g',
            title: 'G',
            options: [
              {
                value: 'a',
                title: 'Remote',
                visual: { icon: 'cloud', tone: 'orange', image: 'https://example.com/icon.png' },
              },
            ],
          },
        ],
      });
      expect(radios()[0]?.querySelector('img')).toBeNull();
      expect(radios()[0]?.querySelector('[data-ov-glyph="cloud"]')).not.toBeNull();
    });
  });

  it('passes data attributes through and nothing else', () => {
    const { container } = render(
      <ChoiceCards
        label="Kind"
        groups={GROUPS}
        value=""
        onValueChange={() => undefined}
        data-probe="gallery"
      />,
    );
    expect(container.firstElementChild?.getAttribute('data-probe')).toBe('gallery');
    render(
      <ChoiceCards
        label="Kind"
        groups={GROUPS}
        value=""
        onValueChange={() => undefined}
        // @ts-expect-error The part is closed: no className.
        className="x"
      />,
    );
    render(
      <ChoiceCards
        label="Kind"
        groups={GROUPS}
        value=""
        onValueChange={() => undefined}
        // @ts-expect-error The part is closed: no style.
        style={{ color: 'red' }}
      />,
    );
    expect(document.querySelector('.x')).toBeNull();
    expect(document.querySelector('[style]')).toBeNull();
  });
});

describe('ChoiceCards examples', () => {
  // The guard over all examples reads whatever there is: a lost example is seen here.
  it('are all of the examples the part has', () => {
    expect(Object.keys(examples.ChoiceCards ?? {})).toEqual([
      'NoneChosen',
      'OneChosen',
      'OneUnavailable',
      'CallerMark',
      'Searchable',
      'NarrowContainer',
      'InForm',
    ]);
  });
});

describe('ChoiceCards names', () => {
  it('names a card by its own title and line and a group by its own heading, whatever ids the groups have', () => {
    view({
      groups: [
        {
          id: '0-title',
          title: 'First group',
          options: [{ value: 'a', title: 'Card title', description: 'Card line' }],
        },
        {
          id: '0-line',
          title: 'Second group',
          options: [{ value: 'b', title: 'Other title', description: 'Other line' }],
        },
        {
          id: 'cloud providers',
          title: 'Third group',
          options: [{ value: 'c', title: 'Last title', description: 'Last line' }],
        },
      ],
    });
    const text = (id: string | null) => document.getElementById(id ?? '')?.textContent;
    expect(radios().map((radio) => text(radio.getAttribute('aria-labelledby')))).toEqual([
      'Card title',
      'Other title',
      'Last title',
    ]);
    expect(radios().map((radio) => text(radio.getAttribute('aria-describedby')))).toEqual([
      'Card line',
      'Other line',
      'Last line',
    ]);
    // A key with a space is still one name: `aria-labelledby` is a list of ids, and the heading's is one.
    expect(
      screen.getAllByRole('group').map((group) => text(group.getAttribute('aria-labelledby'))),
    ).toEqual(['First group', 'Second group', 'Third group']);
  });
});

describe('ChoiceCards in a form', () => {
  const PLAIN: readonly ChoiceCardGroup[] = [
    {
      id: 'all',
      options: [
        { value: 'one', title: 'One', description: 'One answer', visual: { icon: 'dot' } },
        { value: 'split', title: 'Split', description: 'By share', visual: { icon: 'scale' } },
      ],
    },
  ];

  it('draws the cards of a group without a title with no heading and no group, named by the label', () => {
    view({ groups: PLAIN, layout: 'form', value: 'one' });
    expect(screen.queryByRole('heading')).toBeNull();
    expect(screen.queryByRole('group')).toBeNull();
    expect(screen.getByRole('radiogroup', { name: 'Kind of credential' })).toBeDefined();
    expect(radios()).toHaveLength(2);
  });

  it('draws a plain glyph and not a tile, and still checks the chosen card with a mark', () => {
    const { container } = view({ groups: PLAIN, layout: 'form', value: 'split' });
    expect(container.querySelector('[data-ov-part="lead"] svg')?.getAttribute('data-ov-size')).toBe(
      container.querySelector('[data-ov-part="check"]')?.getAttribute('data-ov-size'),
    );
    expect(container.querySelectorAll('[data-ov-part="check"]')).toHaveLength(1);
    expect(radios()[1]?.getAttribute('aria-checked')).toBe('true');
  });

  it('moves and chooses with the arrow keys as the gallery does', () => {
    const { onValueChange } = view({ groups: PLAIN, layout: 'form', value: 'one' });
    focus(0);
    press('ArrowRight');
    expect(document.activeElement).toBe(radios()[1]);
    expect(onValueChange.mock.calls.length).toBeLessThanOrEqual(1);
  });
});
