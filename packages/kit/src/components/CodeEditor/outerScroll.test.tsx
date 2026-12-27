import { describe, expect, it, vi } from 'vitest';
import { followOuterScroll } from './outerScroll';

describe('the editor\'s fixed widgets while the page scrolls', () => {
  const world = () => {
    const page = document.body.appendChild(document.createElement('div'));
    const container = page.appendChild(document.createElement('div'));
    const render = vi.fn<(forceRedraw: boolean) => void>();
    const stop = followOuterScroll(container, { render });
    const widgets = container.appendChild(document.createElement('div'));
    widgets.className = 'overflowingContentWidgets';
    const widget = widgets.appendChild(document.createElement('div'));
    widget.setAttribute('monaco-visible-content-widget', 'true');

    return { page, container, widget, render, stop };
  };

  const scroll = (target: Node) => target.dispatchEvent(new Event('scroll'));

  it('draws the editor again when what holds it scrolls, so that a shown widget is placed at its line', () => {
    const { page, render, stop } = world();
    scroll(page);
    scroll(document);
    expect(render.mock.calls).toEqual([[true], [true]]);
    stop();
    page.remove();
  });

  it('draws nothing while no widget is shown, for a scroll of its own or of another part, and after it is stopped', () => {
    const { page, container, widget, render, stop } = world();
    scroll(container.appendChild(document.createElement('div')));
    scroll(document.body.appendChild(document.createElement('aside')));
    widget.removeAttribute('monaco-visible-content-widget');
    scroll(page);
    widget.setAttribute('monaco-visible-content-widget', 'true');
    stop();
    scroll(page);
    expect(render).not.toHaveBeenCalled();
    page.remove();
  });
});
