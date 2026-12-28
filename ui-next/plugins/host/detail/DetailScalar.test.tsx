import { PENDING_DELAY_MS, SLOW_PENDING_MS } from '@omniviewdev/kit';
import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DetailScope } from './detailScope';
import { DetailFact } from './DetailScalar';
import type { ExtensionBinding, ExtensionPlacement } from '../extensions/extensionAuthority';
import type { ExtensionFeatureResult } from '../extensions/extensionFeature';

// The wait of an extension's fact says "Loading…" and then "Still loading…" in the live region, at the kit's two marks and nowhere sooner: a fact that comes back quickly says nothing.

const feature = vi.hoisted(() => ({ evaluate: vi.fn() }));
vi.mock('../extensions/extensionFeature', () => ({ evaluateExtensionFeature: feature.evaluate }));

const placement = 'overview-section' as unknown as ExtensionPlacement;
const binding = {
  offer: 'fleet/fact',
  declaration: { kind: 'section' },
} as unknown as ExtensionBinding;

function scope(owner = 'depot', image?: string): DetailScope {
  const demand = { signal: new AbortController().signal, generation: 1, binding };
  const authority = {
    beginDemand: () => demand,
    endDemand: () => undefined,
    current: () => true,
    eligible: () => [binding],
    subscribeLinked: () => () => undefined,
    linkedAnswer: () => undefined,
    sourceMark: (id: string) => (id === 'fleet' && image !== undefined ? { image } : undefined),
  };
  return { authority, owner, current: () => true } as unknown as DetailScope;
}

const status = () => screen.getByRole('status', { name: 'Fact' });

const advance = async (ms: number) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  feature.evaluate.mockReset();
});

describe("the mark of an extension's card", () => {
  it('is the picture of another plugin, and nothing for the page’s own plugin or one with no picture', async () => {
    feature.evaluate.mockReturnValue(new Promise<ExtensionFeatureResult>(() => undefined));
    const image = '/_/plugins/fleet/icon?v=1';
    for (const [of, drawn] of [
      [scope('depot', image), image],
      [scope('fleet', image), null],
      [scope('depot'), null],
    ] as const) {
      const { container } = render(
        <DetailFact
          scope={of}
          placement={placement}
          binding={binding}
          label="Fact"
          refreshes={0}
        />,
      );
      await advance(0);
      expect(container.querySelector('img')?.getAttribute('src') ?? null).toBe(drawn);
      cleanup();
    }
  });
});

describe("the wait of an extension's fact", () => {
  it('says nothing for a wait shorter than the pending delay, then "Loading…", then "Still loading…" at the slow mark', async () => {
    feature.evaluate.mockReturnValue(new Promise<ExtensionFeatureResult>(() => undefined));
    render(
      <DetailFact
        scope={scope()}
        placement={placement}
        binding={binding}
        label="Fact"
        refreshes={0}
      />,
    );
    await advance(0);

    await advance(PENDING_DELAY_MS - 1);
    expect(status()).toBeEmptyDOMElement();
    await advance(1);
    expect(status()).toHaveTextContent('Loading…');
    await advance(SLOW_PENDING_MS - PENDING_DELAY_MS - 1);
    expect(status()).toHaveTextContent('Loading…');
    await advance(1);
    expect(status()).toHaveTextContent('Still loading…');
  });

  it('says nothing at all when the fact comes back before the delay', async () => {
    const answer = Promise.withResolvers<ExtensionFeatureResult>();
    feature.evaluate.mockReturnValue(answer.promise);
    render(
      <DetailFact
        scope={scope()}
        placement={placement}
        binding={binding}
        label="Fact"
        refreshes={0}
      />,
    );
    await advance(100);
    answer.resolve({ label: 'Bay', value: 'north' });
    await advance(0);
    await advance(2000);

    expect(screen.getByText('north')).toBeInTheDocument();
    expect(screen.getByRole('status', { name: 'Fact' })).toBeEmptyDOMElement();
  });
});
