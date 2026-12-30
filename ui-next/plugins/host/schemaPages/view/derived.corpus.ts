import type { ResourceAddress, TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { createLowering } from './lower';
import { DERIVED_VIEW } from './view';

/** What the host's own view draws of one object whose body was read, or was not. */
export const derivedSections = (
  address: ResourceAddress,
  displayName: string | undefined,
  body: Value | undefined,
  presentation: TypePresentation | undefined,
) =>
  createLowering()(DERIVED_VIEW, { address, displayName, body, missing: 'pending', presentation });

// The records that the Overview of the host's page is held to: `derived.golden.json` is what the page drew of each before a view made it, compared as data.

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
const list = (value: Value[]): Value => ({ kind: 'list', value });
const int = (value: string): Value => ({ kind: 'int64', value });
const none: Value = { kind: 'null' };

export type Corpus = {
  readonly name: string;
  readonly address: ResourceAddress;
  readonly displayName?: string;
  readonly body?: Value;
  readonly presentation?: TypePresentation;
};

const at = (id: string, scope: ResourceAddress['scope'] = []): ResourceAddress => ({
  provider: 'acme',
  authority: 'a1',
  type: 'pumps',
  scope,
  id,
});

const full: TypePresentation = {
  createdField: ['meta', 'made'],
  leavingField: ['meta', 'going'],
  statusField: ['phase'],
  statusRoles: { Ready: 'healthy', Waiting: 'attention', Broken: 'error' },
  statusConditions: [{ type: 'Settled', true: 'Ready', false: 'Waiting' }],
  conditionsField: {
    path: ['state', 'checks'],
    type: 'name',
    status: 'ok',
    reason: 'why',
    message: 'said',
    time: 'at',
  },
  columns: [
    { id: 'phase', title: 'Phase', path: ['phase'], cell: 'status', priority: 0 },
    { id: 'issuer', title: 'Issuer', path: ['spec', 'issuer'], cell: 'text', priority: 0 },
    { id: 'size', title: 'Size', path: ['spec', 'size'], cell: 'number', priority: 0 },
    { id: 'big', title: 'Big', path: ['spec', 'big'], cell: 'number', priority: 0 },
    { id: 'paused', title: 'Paused', path: ['spec', 'paused'], cell: 'bool', priority: 0 },
    { id: 'renewed', title: 'Renewed', path: ['spec', 'renewed'], cell: 'time', priority: 0 },
    { id: 'missing', title: 'Missing', path: ['spec', 'gone'], cell: 'text', priority: 0 },
    { id: 'wide', title: 'Wide', path: ['spec', 'wide'], cell: 'text', priority: 1 },
    { id: 'secret', title: 'Secret', path: ['spec', 'secret'], cell: 'text', priority: 0 },
  ],
};

const check = (name: string, ok: string, more: Record<string, Value> = {}): Value =>
  map({ name: text(name), ok: text(ok), at: text('2026-11-17T02:08:43Z'), ...more });

const spec = map({
  issuer: text('selfsigned'),
  size: int('3'),
  big: int('9223372036854775807'),
  paused: { kind: 'bool', value: false },
  renewed: text('2026-11-18T10:00:00Z'),
  wide: text('not said'),
  secret: text('(hidden: may be secret)'),
});

export const CORPUS: readonly Corpus[] = [
  {
    name: 'every part of a presentation',
    address: at('alpha', [{ dimension: 'storeRoom', value: 'shop' }]),
    displayName: 'Alpha pump',
    presentation: full,
    body: map({
      meta: map({ made: text('2026-11-17T02:08:43Z') }),
      phase: text('Broken'),
      spec,
      state: map({
        checks: list([
          check('Settled', 'False', {
            why: text('Stuck'),
            said: text('the valve does not answer'),
          }),
          check('Other', 'True'),
          check('Other', 'Unknown'),
        ]),
      }),
    }),
  },
  {
    name: 'leaving',
    address: at('beta'),
    presentation: full,
    body: map({
      meta: map({ going: text('2026-11-18T00:00:00Z') }),
      phase: text('Ready'),
      state: map({ checks: list([check('Settled', 'True')]) }),
    }),
  },
  {
    name: 'conditions that are no list',
    address: at('beta'),
    presentation: full,
    body: map({ state: map({ checks: text('none') }) }),
  },
  {
    name: 'conditions that are null',
    address: at('beta'),
    presentation: full,
    body: map({ state: map({ checks: none }) }),
  },
  { name: 'nothing', address: at('beta'), presentation: full, body: map({}) },
  {
    name: 'an empty list of conditions',
    address: at('beta'),
    presentation: full,
    body: map({ state: map({ checks: list([]) }) }),
  },
  {
    name: 'conditions with no status',
    address: at('beta'),
    presentation: {
      statusField: ['phase'],
      statusRoles: { Degraded: 'error' },
      conditionsField: {
        path: ['checks'],
        type: 'name',
        withoutStatus: true,
        reason: 'why',
        message: 'said',
      },
    },
    body: map({
      phase: text('Degraded'),
      checks: list([map({ name: text('SyncError'), why: text('Denied'), said: text('refused') })]),
    }),
  },
  { name: 'no presentation', address: at('beta'), displayName: 'beta', body: map({ spec }) },
  {
    name: 'no body',
    address: at('beta', [{ dimension: 'shelfName', value: '' }]),
    displayName: '',
    presentation: full,
  },
];
