import { expect, it, vi } from 'vitest';
import { createAddresses } from './addresses';

it('asks no caller about an address that is too long, or that was left out for it', () => {
  const resolveLink = vi.fn((href: string) => `https://a.test/${href}`);
  const resolveImage = vi.fn(({ src }: { readonly src: string }) => `https://a.test/${src}`);
  const { link, picture } = createAddresses({ baseUrl: undefined, resolveLink, resolveImage });
  for (const address of ['data:,', 'a'.repeat(9000)]) {
    expect(link(address)).toBe('');
    expect(picture(address, 'Logo')).toBe('');
  }

  expect(resolveLink).not.toHaveBeenCalled();
  expect(resolveImage).not.toHaveBeenCalled();
  expect(link('guide')).toBe('https://a.test/guide');
  expect(picture('b.png', 'Logo')).toBe('https://a.test/b.png');
});
