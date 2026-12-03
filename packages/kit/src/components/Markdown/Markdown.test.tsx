import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Markdown } from './Markdown';

describe('Markdown', () => {
  it('renders release documentation and delegates explicit web links without navigation', async () => {
    const open = vi.fn();
    render(<Markdown label="Release notes" source={'# Release\n\n| Item | State |\n| --- | --- |\n| One | Ready |\n\n[Docs](https://example.com/docs)'} onOpenLink={open} />);
    expect(await screen.findByRole('heading', { name: 'Release' })).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: 'Ready' })).toBeInTheDocument();
    expect(fireEvent.click(screen.getByRole('link', { name: 'Docs' }))).toBe(false);
    expect(open).toHaveBeenCalledWith('https://example.com/docs');
  });

  it('does not load remote images, render HTML, or turn unsafe and relative URLs into links', async () => {
    render(<Markdown label="Readme" source={'## Intro\n\n<script>hidden text</script>\n\n![Badge](https://example.com/badge) [Unsafe](javascript:alert%281%29) [Relative](/local)'} />);
    expect(await screen.findByRole('heading', { name: 'Intro' })).toBeInTheDocument();
    expect(screen.getByText(/Badge/)).toBeInTheDocument();
    expect(screen.getByText(/Unsafe/)).toBeInTheDocument();
    expect(screen.queryByText(/hidden text/)).not.toBeInTheDocument();
    expect(screen.queryByRole('img')).not.toBeInTheDocument();
    expect(screen.queryByRole('link')).not.toBeInTheDocument();
  });
});
