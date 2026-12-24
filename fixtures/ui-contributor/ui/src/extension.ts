import { actions, tabs } from '@fixture/npm-owner-points';
import { defineMenuOffer, definePlugin, defineViewOffer } from '@omniviewdev/runtime/ui/extensions/v2';

// A route-less contributor in the way an author writes one from the three npm packages: a menu item that tells something, and a tab.
const describe = defineMenuOffer(actions.protocol, {
  label: 'Describe',
  requests: ['kind', 'name'],
  targets: [actions],
  action: { kind: 'info' },
});
const facts = defineViewOffer(tabs.protocol, {
  label: 'Facts',
  requests: ['kind', 'name'],
  targets: [tabs],
});

export default definePlugin({
  id: 'fixture-npm-contributor',
  offers: { describe, facts },
});
