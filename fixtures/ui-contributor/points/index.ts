import { definePoint, defineProtocol } from '@omniviewdev/runtime/ui/extensions/v1';

// The owner's contract: what a thing is (`kind`, `name`) and where a contributor may add to it. Each point keeps its inferred `const` type, so a contributor's compiler can read the facts.
const facts = { kind: 'string', name: 'string' } as const;

/** An item in the menu of a thing. */
export const actions = definePoint(
  'fixture-npm-owner',
  'actions',
  defineProtocol('fixture-npm-owner/actions@1', { kind: 'menu', fields: facts }),
  { label: 'Fixture actions', placement: 'context-menu' },
);

/** A tab on the page of a thing. */
export const tabs = definePoint(
  'fixture-npm-owner',
  'tabs',
  defineProtocol('fixture-npm-owner/tabs@1', { kind: 'view', fields: facts }),
  { label: 'Fixture tabs', placement: 'detail-tab' },
);
