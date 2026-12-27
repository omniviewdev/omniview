import { actions, tabs } from '@fixture/npm-owner-points';
import { defineOffer, definePlugin } from '@omniviewdev/runtime/ui/extensions/v2';

// A route-less contributor in the way an author writes one from the three npm packages: a menu item that tells something, and a tab.
const describe = defineOffer(actions, {
  label: 'Describe',
  requests: ['kind', 'name'],
  action: { kind: 'info' },
});
const facts = defineOffer(tabs, {
  label: 'Facts',
  requests: ['kind', 'name'],
});

export default definePlugin({
  id: 'fixture-npm-contributor',
  offers: { describe, facts },
});
