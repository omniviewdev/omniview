import { describe, expect, it, vi } from 'vitest';
import type { NoticesStore } from '../../../shell/core/notices';
import { connection, connectionStore, organizationStore, saidOf } from '../home/homeTesting';
import { createCards, type CardsDeps } from './cards';
import { card, refusal, set } from './cardTesting';

// The cards of a window (cards.ts): where one can be edited, which one is open, and the notice after a change with its Undo.

const settled = async () =>
  new Promise((resolve) => {
    setTimeout(resolve);
  });
const A = connection('acme', 'a', 'staging', 'connected', { sourceName: 'arn:staging' });

function made(over: Partial<CardsDeps> = {}) {
  const organization = organizationStore({
    ...saidOf([A, connection('keeper', 'k', 'kept')]),
    keepers: ['keeper'],
  });
  const store = connectionStore([A]);
  const notify = vi.fn<NoticesStore['notify']>();
  const cards = createCards({ organization, store, notify, ...over });
  const undo = () => {
    const [notice] = notify.mock.calls.at(-1) ?? [];
    notice?.actions?.[0]?.run?.({ id: 'n', action: 'undo', event: undefined });
  };

  return { cards, organization, store, notify, undo };
}

describe('where a card can be edited', () => {
  it('is here, but for an app that keeps its own, and nowhere before the host has said which those are', () => {
    const { cards, organization } = made();
    expect(cards.where('acme')).toBe('here');
    expect(cards.where('keeper')).toBe('app');
    organization.say(undefined, 'asked');
    expect(cards.where('acme')).toBeUndefined();
  });

  it('opens one sheet at a time, by the name that the person reads, and none for an app that keeps its own', () => {
    const { cards } = made();
    const told = vi.fn();
    cards.subscribe(told);
    cards.edit('acme', 'a');
    expect(cards.getSnapshot()).toMatchObject({ plugin: 'acme', key: 'a', name: 'staging' });
    expect(told).toHaveBeenCalledTimes(1);
    cards.close(1);
    expect(cards.getSnapshot()).toBeUndefined();
    cards.edit('keeper', 'k');
    expect(cards.getSnapshot()).toBeUndefined();
  });

  it('names one that is not listed as Home does', () => {
    const { cards, organization } = made();
    organization.say(
      saidOf([A, connection('acme', 'old', 'old one')], {
        rows: { 'acme/old': { place: 'notListed' } },
      }),
    );
    cards.edit('acme', 'old');
    expect(cards.getSnapshot()).toMatchObject({ name: 'old one' });
  });
});

describe('a rename made while the sheet is open', () => {
  it('is the name the sheet and the notice say', () => {
    const { cards, store, notify } = made();
    cards.edit('acme', 'a');
    store.set({ connections: [{ ...A, name: 'renamed' }] });

    expect(cards.getSnapshot()?.follow?.name()).toBe('renamed');
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    expect(notify.mock.lastCall?.[0]).toMatchObject({ detail: 'renamed' });
  });
});

describe('an answer of a sheet that was closed', () => {
  it('leaves the sheet open that was opened since', () => {
    const { cards } = made();
    cards.edit('acme', 'a');
    const first = cards.getSnapshot()?.serial ?? 0;
    cards.close(first);
    cards.edit('acme', 'a');
    const second = cards.getSnapshot();
    cards.close(first);
    expect(cards.getSnapshot()).toBe(second);
  });

  it('is told in a notice', () => {
    const { cards, notify } = made();
    cards.unsaved({ name: 'staging', reason: 'Too long.' });
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'error',
      title: "Couldn't save the details",
      detail: 'staging: Too long.',
    });
  });
});

describe('the notice after a change', () => {
  it('undoes the change', async () => {
    const { cards, organization, notify, undo } = made();
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'success',
      title: 'Details saved',
      detail: 'staging',
    });
    undo();
    await settled();
    expect(organization.undo).toHaveBeenCalledWith(expect.any(String), 9);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'info',
      title: 'Change undone',
      detail: 'staging',
    });
  });

  it('says why a change is not undone, in the sentence of the host', async () => {
    const { cards, organization, notify, undo } = made();
    organization.undo.mockRejectedValue(refusal('This was changed later. Undo that change first.'));
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    undo();
    await settled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'error',
      title: "Couldn't undo",
      detail: 'This was changed later. Undo that change first.',
    });
  });

  it('stays offered after a refusal, for when the later change is undone', async () => {
    const { cards, organization, notify, undo } = made();
    organization.undo.mockRejectedValueOnce(
      refusal('You changed this again today 14:02. Undo that change first.'),
    );
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    undo();
    await settled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: "Couldn't undo",
      actions: [{ label: 'Try again' }],
    });
    undo();
    await settled();
    expect(organization.undo).toHaveBeenLastCalledWith(expect.any(String), 9);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
  });

  it('asks again with the same operation where nobody knows whether it was undone', async () => {
    const { cards, organization, notify, undo } = made();
    organization.undo.mockRejectedValueOnce(new Error('Failed to fetch'));
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    undo();
    await settled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: "Couldn't undo",
      actions: [{ label: 'Try again' }],
    });
    undo();
    await settled();
    const [[first], [second]] = organization.undo.mock.calls;
    expect(second).toBe(first);
    expect(notify.mock.lastCall?.[0]).toMatchObject({ title: 'Change undone' });
  });

  it('is one for each save, each with its own Undo', async () => {
    const { cards, organization, notify } = made();
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9 });
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 12 });
    const saves = notify.mock.calls.map(([notice]) => notice);
    expect(new Set(saves.map(({ key }) => key)).size).toBe(2);
    expect(saves.every(({ key }) => key !== undefined && key !== '')).toBe(true);
    for (const notice of saves) {
      notice.actions?.[0]?.run?.({ id: 'n', action: 'undo', event: undefined });
    }

    await settled();
    expect(organization.undo.mock.calls.map(([, revision]) => revision)).toEqual([9, 12]);
  });

  it('has no Undo for a change that is too large for it, and says so', () => {
    const { cards, notify } = made();
    cards.saved({ plugin: 'acme', key: 'a', name: 'staging', revision: 9, final: true });
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Details saved',
      detail: 'staging. This cannot be undone.',
      actions: undefined,
    });
  });
});

describe('a favourite', () => {
  it('is set and taken away with the revision that the host holds', async () => {
    const { cards, organization } = made();
    organization.card.mockResolvedValue(card({ favourite: set('', 4) }));
    await expect(cards.favourites([{ plugin: 'acme', key: 'a' }], false)).resolves.toBe(true);
    expect(organization.change).toHaveBeenLastCalledWith({
      operation: expect.any(String) as string,
      seen: 5,
      steps: [{ do: 'clear', at: 'acme/a', field: 'favourite', was: 4 }],
    });
    await cards.favourites([{ plugin: 'acme', key: 'a' }], true);
    expect(organization.change).toHaveBeenCalledTimes(1);
    organization.card.mockResolvedValue(card());
    await cards.favourites([{ plugin: 'acme', key: 'a' }], true);
    expect(organization.change.mock.lastCall?.[0].steps).toEqual([
      { do: 'set', at: 'acme/a', field: 'favourite', value: true, was: 0 },
    ]);
  });

  it('of several is one change, of those that have it otherwise, and is told with an Undo', async () => {
    const { cards, organization, notify } = made();
    organization.card.mockImplementation(async (_plugin, key) =>
      Promise.resolve(card(key === 'a' ? { favourite: set('', 4) } : {})),
    );
    const three = ['a', 'b', 'c'].map((key) => ({ plugin: 'acme', key }));
    await expect(cards.favourites(three, true, '1 is left out.')).resolves.toBe(true);
    expect(organization.change).toHaveBeenCalledTimes(1);
    expect(organization.change.mock.lastCall?.[0].steps.map(({ at }) => at)).toEqual([
      'acme/b',
      'acme/c',
    ]);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      title: 'Added 2 connections to favorites',
      detail: '1 is left out.',
      actions: [{ label: 'Undo' }],
    });
    await cards.favourites([{ plugin: 'acme', key: 'b' }], true, '1 is left out.');
    expect(notify.mock.lastCall?.[0], 'the only one of two').toMatchObject({
      title: 'Added 1 connection to favorites',
      detail: '1 is left out.',
      actions: [{ label: 'Undo' }],
    });
  });

  it('of many is read in parts, and one that cannot be read sends nothing and says so', async () => {
    const { cards, organization, notify } = made();
    let open = 0;
    let most = 0;
    organization.card.mockImplementation(async (_plugin, key) => {
      open += 1;
      most = Math.max(most, open);
      await Promise.resolve();
      open -= 1;
      if (key === '119') {
        throw new Error('gone');
      }

      return card();
    });
    const many = Array.from({ length: 120 }, (_, at) => ({ plugin: 'acme', key: String(at) }));
    await expect(cards.favourites(many, true)).resolves.toBe(false);
    expect(most).toBeLessThanOrEqual(50);
    expect(organization.change).not.toHaveBeenCalled();
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      detail: "The details can't be read now. Nothing was changed.",
    });
  });

  it('that is refused is told', async () => {
    const { cards, organization, notify } = made();
    organization.change.mockRejectedValue(refusal('Omniview is closing.'));
    await expect(cards.favourites([{ plugin: 'acme', key: 'a' }], true)).resolves.toBe(false);
    expect(notify.mock.lastCall?.[0]).toMatchObject({
      severity: 'error',
      title: "Couldn't change favorites",
      detail: 'Omniview is closing.',
    });
  });
});
