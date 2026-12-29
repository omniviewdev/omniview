import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { useMarkdownOutline } from '../Markdown';
import { DocumentLayout } from './DocumentLayout';

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const facts = vi.fn((isRoomy: boolean) => <p>{isRoomy ? 'Roomy' : 'Tight'}</p>);
function Page() {
  return (
    <DocumentLayout label="Manual" outline={useMarkdownOutline()} facts={facts}>
      Words
    </DocumentLayout>
  );
}

function sized(width: number, height: number, top: number) {
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockReturnValue(width);
  vi.spyOn(Element.prototype, 'clientHeight', 'get').mockReturnValue(height);
  vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockReturnValue(top);
  render(<Page />);
  return screen.getByRole('region', { name: 'Manual' });
}

it('stands the facts beside the text, and says whether the outline keeps its rows', () => {
  expect(sized(1000, 800, 300).textContent).toBe('Words');
  expect(screen.getByText('Roomy')).toBeDefined();
});

it('says that there is no room where the facts would take that of the outline', () => {
  sized(1000, 500, 300);
  expect(screen.getByText('Tight')).toBeDefined();
});

it('stands the facts above the text of a narrow pane, inside of what scrolls', () => {
  expect(sized(700, 800, 300).textContent).toBe('TightWords');
});
