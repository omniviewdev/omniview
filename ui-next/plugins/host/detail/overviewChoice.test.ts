import { describe, expect, it } from 'vitest';

import {
  chooseOverview,
  HOST_VIEW,
  OWNER_VIEW,
  type OverviewOffer,
  type OverviewVisit,
} from './overviewChoice';

const offer = (id: string, more: Partial<OverviewOffer> = {}): OverviewOffer => ({
  id,
  exact: true,
  state: 'ready',
  ...more,
});
const owner = offer(OWNER_VIEW);
const shows = (offers: readonly OverviewOffer[], more: Partial<OverviewVisit> = {}) =>
  chooseOverview({ page: 'host', offers, pick: undefined, waitedOut: false, ...more });

describe('whose Overview a person sees', () => {
  it('is the host\u2019s where no plugin has a view', () => {
    expect(shows([])).toEqual({ show: HOST_VIEW });
  });

  it('is the owner\u2019s over any other\u2019s, and one other\u2019s where it is alone', () => {
    expect(shows([offer('gears/view'), owner])).toEqual({ show: OWNER_VIEW });
    expect(shows([offer('gears/view')])).toEqual({ show: 'gears/view' });
  });

  it('is, of two others, the one that names the type over a pattern, and neither of two equals, in any order', () => {
    const named = offer('gears/view');
    const pattern = offer('cogs/view', { exact: false });
    for (const offers of [
      [named, pattern],
      [pattern, named],
    ]) {
      expect(shows(offers)).toEqual({ show: 'gears/view' });
    }

    expect(shows([named, offer('cogs/view')])).toEqual({ show: HOST_VIEW });
    expect(shows([pattern, offer('bolts/view', { exact: false })])).toEqual({ show: HOST_VIEW });
    expect(shows([named, offer('cogs/view'), pattern])).toEqual({ show: HOST_VIEW });
  });

  it('is the owner\u2019s on a page the owner wrote, until the person picks', () => {
    expect(shows([offer('gears/view')], { page: 'plugin' })).toEqual({ show: OWNER_VIEW });
    expect(shows([offer('gears/view')], { page: 'plugin', pick: 'gears/view' })).toEqual({
      show: 'gears/view',
    });
    expect(shows([offer('gears/view')], { page: 'plugin', pick: HOST_VIEW })).toEqual({
      show: HOST_VIEW,
    });
  });

  it('is the pick, over every rule', () => {
    expect(shows([owner, offer('gears/view')], { pick: 'gears/view' })).toEqual({
      show: 'gears/view',
    });
    expect(shows([owner], { pick: HOST_VIEW })).toEqual({ show: HOST_VIEW });
  });

  it('is the first rule that fits where the picked one is off, gone or does not fit', () => {
    expect(shows([owner], { pick: 'gears/view' })).toEqual({ show: OWNER_VIEW });
    expect(shows([], { pick: OWNER_VIEW })).toEqual({ show: HOST_VIEW });
    expect(shows([], { pick: 'gears/view', page: 'plugin' })).toEqual({ show: OWNER_VIEW });
  });

  it('waits with still bars for a plugin that starts, and then shows the fallback for the visit', () => {
    const starting = offer('gears/view', { state: 'starting' });
    expect(shows([starting])).toEqual({ show: 'gears/view', waiting: true });
    expect(shows([starting], { waitedOut: true })).toEqual({ show: HOST_VIEW });
    expect(shows([owner, starting], { pick: 'gears/view', waitedOut: true })).toEqual({
      show: OWNER_VIEW,
    });
    expect(shows([starting], { pick: 'gears/view', page: 'plugin', waitedOut: true })).toEqual({
      show: OWNER_VIEW,
    });
    expect(shows([offer(OWNER_VIEW, { state: 'starting' })], { waitedOut: true })).toEqual({
      show: HOST_VIEW,
    });
    // One that starts and would not show holds nothing back.
    expect(shows([owner, starting])).toEqual({ show: OWNER_VIEW });
  });

  it('puts the fallback in the place of a view that failed, and says whose it was', () => {
    const failed = offer('gears/view', { state: 'failed' });
    expect(shows([failed])).toEqual({ show: HOST_VIEW, failed: 'gears/view' });
    expect(shows([owner, failed], { pick: 'gears/view' })).toEqual({
      show: OWNER_VIEW,
      failed: 'gears/view',
    });
    expect(shows([failed], { pick: 'gears/view', page: 'plugin' })).toEqual({
      show: OWNER_VIEW,
      failed: 'gears/view',
    });
    expect(shows([offer(OWNER_VIEW, { state: 'failed' })])).toEqual({
      show: HOST_VIEW,
      failed: OWNER_VIEW,
    });
  });
});
