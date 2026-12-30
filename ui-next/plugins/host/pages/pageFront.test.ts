import { describe, expect, it, vi } from 'vitest';
import { pageFrontOf, type PageFrontWindow } from './pageFront';
import type { PageFacts } from '../context/context';

const question = { id: 'q-1', title: 'Delete web?', label: 'Delete', destructive: true };
const reference = {
  address: { provider: 'acme', authority: 'a', type: 'gadgets', scope: [], id: 'web' },
  incarnation: '1',
};
const request = {
  route: { connection: 'north' },
  action: 'delete',
  input: { kind: 'null' },
  reference,
} as const;

const locations = { list: { page: 'list' }, other: { page: 'other' } };
const facts = (
  plugin: string,
  tabId: string,
  visit = 1,
  connection = 'north',
  location: keyof typeof locations = 'list',
) =>
  ({
    route: { plugin },
    active: { tabId, visit, location: locations[location] },
    connection: { verified: connection },
  }) as unknown as PageFacts;

function setup() {
  let now = facts('acme', 'one');
  let focused = true;
  let kept = false;
  const askPage = vi.fn<PageFrontWindow['askPage']>(async () => true);
  const shown: PageFrontWindow = {
    facts: () => now,
    focused: () => focused,
    kept: () => kept,
    subscribe: () => () => undefined,
    askPage,
  };
  const front = (plugin = 'acme') =>
    pageFrontOf(shown, plugin, request, new AbortController().signal);
  return {
    front,
    askPage,
    keep: () => {
      kept = true;
    },
    go: (next: PageFacts) => {
      now = next;
    },
    blur: () => {
      focused = false;
    },
  };
}

describe('a page in front', () => {
  it("is the plugin's page on screen in the focused window, and no other", () => {
    const { front, blur } = setup();
    expect(front('other')).toBeUndefined();
    expect(front()).toBeDefined();
    blur();
    expect(front()).toBeUndefined();
  });

  // The pages of one plugin share one runtime, so which of its tabs called cannot be told: a tab read in another connection than the one on screen is not the tab in front.
  it("is not the plugin's tab of another connection, hidden behind the one on screen", () => {
    const { front, go } = setup();
    go(facts('acme', 'two', 1, 'south'));
    expect(front()).toBeUndefined();
  });

  it('stands behind another tab too, while its own tab stays at the page', async () => {
    const { front, askPage, go, keep } = setup();
    await front()!(question);
    keep();
    go(facts('acme', 'two'));
    expect(askPage.mock.calls[0][2].stands()).toBe(true);
    go(facts('acme', 'one', 1, 'north', 'other'));
    expect(askPage.mock.calls[0][2].stands()).toBe(false);
  });

  it('asks over what the request names, and stands while that page does', async () => {
    const { front, askPage, go } = setup();
    await expect(front()!(question)).resolves.toBe(true);
    const [item, asked, { stands }] = askPage.mock.calls[0];
    expect([item.ref.target, asked]).toEqual([
      { pluginID: 'acme', route: request.route, reference },
      question,
    ]);
    expect(stands()).toBe(true);
    go(facts('acme', 'two'));
    expect(stands()).toBe(false);
    go(facts('acme', 'one', 2));
    expect(stands()).toBe(false);
    go(facts('acme', 'one'));
    expect(stands()).toBe(true);
    // The tab and its visit stay through a move to another page in it.
    go(facts('acme', 'one', 1, 'north', 'other'));
    expect(stands()).toBe(false);
  });
});
