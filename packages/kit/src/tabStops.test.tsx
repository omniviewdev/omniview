import { render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { examples } from './examples';
import { IconButton } from './components/IconButton';
import { RovingGroup } from './components/RovingGroup';

// WebKit's Tab passes by a button, a link, a checkbox, a radio, a range and a colour input that names no tabindex (rule 19: every control is a Tab stop). This reads the attribute of every one the kit's examples draw.
const NEEDS_TABINDEX = 'button, a[href], input[type="checkbox"], input[type="radio"], input[type="range"], input[type="color"]';

// The kit's Checkbox and the link of a page's path get theirs in #1963.
const ELSEWHERE = 'input[type="checkbox"][class*="_box_"], button[class*="_crumbLink_"]';

describe('the Tab stops of the parts in WebKit', () => {
  // jsdom has neither: the parts that measure themselves or paint a canvas are drawn all the same.
  beforeEach(() => {
    vi.stubGlobal('ResizeObserver', class {
      readonly observe = vi.fn();
      readonly unobserve = vi.fn();
      readonly disconnect = vi.fn();
    });
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(null);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('a roving group keeps one stop with icon buttons in it, and an unavailable one stays among them', () => {
    render(<RovingGroup label="Tools"><IconButton icon="close" label="One" /><IconButton icon="plus" label="Two" disabledReason="Not here." /></RovingGroup>);
    expect(screen.getAllByRole('button').map((button) => button.getAttribute('tabindex'))).toEqual(['0', '-1']);
  });

  it('every button, link and toggle input an example draws names its tabindex', () => {
    const missing = new Set<string>();
    for (const [part, set] of Object.entries(examples)) {
      // The graph canvas is not changed here.
      if (part.startsWith('Graph')) {
        continue;
      }

      for (const [name, Example] of Object.entries(set)) {
        const view = render(<Example />);

        for (const element of view.baseElement.querySelectorAll(NEEDS_TABINDEX)) {
          if (!element.hasAttribute('tabindex') && !element.matches(`:disabled, ${ELSEWHERE}`)) {
            missing.add(`${part}.${name}: ${element.outerHTML.slice(0, 110)}`);
          }
        }

        view.unmount();
      }
    }

    expect([...missing]).toEqual([]);
  });
});
