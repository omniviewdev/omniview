import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CopyButton } from './CopyButton';

const write = vi.fn<(text: string) => Promise<void>>();

beforeEach(() => {
  vi.useFakeTimers();
  write.mockReset().mockResolvedValue();
  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText: write },
  });
});

afterEach(() => {
  vi.useRealTimers();
  Reflect.deleteProperty(navigator, 'clipboard');
});

const press = async (name: string) => {
  await act(async () => {
    fireEvent.click(screen.getByRole('button', { name }));
  });
};

const wait = (ms: number) => {
  act(() => {
    vi.advanceTimersByTime(ms);
  });
};

const said = () => screen.getByRole('status').textContent.trim();

describe('CopyButton', () => {
  it('writes the text, says Copied by name and politely, and is Copy again after two seconds', async () => {
    render(<CopyButton label="name server a" text="a.example." />);
    await press('Copy name server a');
    expect(write).toHaveBeenCalledWith('a.example.');
    expect(screen.getByRole('button', { name: 'Copied name server a' })).toBeTruthy();
    expect(said()).toBe('Copied name server a');
    wait(2000);
    expect(screen.getByRole('button', { name: 'Copy name server a' })).toBeTruthy();
    expect(said()).toBe('');
  });

  it('makes a long text only when it is pressed, and says why there is none', async () => {
    const make = vi.fn(() => 'made');
    const { rerender } = render(
      <CopyButton label="file" text={make} disabledReason="Still being read." />,
    );
    await press('Copy file');
    expect(write).not.toHaveBeenCalled();
    rerender(<CopyButton label="file" text={make} />);
    expect(make).not.toHaveBeenCalled();
    await press('Copy file');
    expect(write).toHaveBeenCalledWith('made');
    expect(said()).toBe('Copied file');
  });

  it('draws its words with face="words"', async () => {
    render(<CopyButton label="record" text="x" face="words" />);
    expect(screen.getByRole('button').textContent).toBe('Copy record');
    await press('Copy record');
    expect(screen.getByRole('button').textContent).toBe('Copied');
  });

  it('is Copy again at once when what it copies changes', async () => {
    const { rerender } = render(<CopyButton label="value" text="one" />);
    await press('Copy value');
    rerender(<CopyButton label="value" text="two" />);
    expect(screen.getByRole('button', { name: 'Copy value' })).toBeTruthy();
    expect(said()).toBe('');
    rerender(<CopyButton label="value" text="one" />);
    expect(screen.getByRole('button', { name: 'Copy value' })).toBeTruthy();
  });

  it('never says Copied when the clipboard refuses or is missing', async () => {
    write.mockRejectedValue(new Error('denied'));
    render(<CopyButton label="value" text="one" />);
    await press('Copy value');
    expect(said()).toBe('Couldn’t copy value');
    expect(screen.queryByRole('button', { name: /Copied/ })).toBeNull();

    Reflect.deleteProperty(navigator, 'clipboard');
    wait(2000);
    await press('Copy value');
    expect(said()).toBe('Couldn’t copy value');
  });

  it('says nothing of a copy that ends after the text has changed', async () => {
    let done: () => void = () => undefined;
    write.mockReturnValue(
      new Promise<void>((resolve) => {
        done = resolve;
      }),
    );
    const { rerender } = render(<CopyButton label="value" text="one" />);
    await press('Copy value');
    rerender(<CopyButton label="value" text="two" />);
    await act(async () => {
      done();
    });
    expect(screen.getByRole('button', { name: 'Copy value' })).toBeTruthy();
    expect(said()).toBe('');
  });
});
