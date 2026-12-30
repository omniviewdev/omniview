import type { DetailListSection } from '@omniviewdev/runtime/ui/pages/v1';
import type { TypePresentation, Value } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';

import { HIDDEN_CELL } from '../../../page/sectionClip';
import { COVERED } from './conceal';
import { identity } from './overview';
import { derivedSections } from './view/derived.corpus';

const text = (value: string): Value => ({ kind: 'string', value });
const map = (value: Record<string, Value>): Value => ({ kind: 'map', value });
const list = (value: Value[]): Value => ({ kind: 'list', value });

const presentation: TypePresentation = {
  conditionsField: {
    path: ['checks'],
    type: 'name',
    status: 'ok',
    reason: 'why',
    message: 'said',
    time: 'at',
  },
  statusConditions: [{ type: 'Settled', true: 'Ready', false: 'Waiting' }],
  statusRoles: { Ready: 'healthy', Waiting: 'attention' },
};

const section = (...checks: Value[]) =>
  derivedSections(
    { provider: 'acme', authority: 'a1', type: 'pumps', scope: [], id: 'alpha' },
    undefined,
    map({ checks: list(checks) }),
    presentation,
  ).find((candidate) => candidate.id === 'conditions') as DetailListSection;

describe('the conditions of an object of a type nobody knows in advance', () => {
  const settled = map({
    name: text('Settled'),
    ok: text('True'),
    at: text('2026-11-17T02:08:43Z'),
  });
  const broken = map({
    name: text('Settled'),
    ok: text('False'),
    why: text('Stuck'),
    said: text('the valve does not answer'),
    at: text('2026-11-17T02:09:00Z'),
  });

  it('are a list of one line each, with a reason and a message and without', () => {
    for (const row of section(settled, broken).rows) {
      expect(row).not.toHaveProperty('detail');
    }

    expect(section(broken).rows[0]).toEqual({
      id: '0:Settled',
      lead: { kind: 'status', label: 'Settled', role: 'attention' },
      title: { kind: 'text', text: 'False \u00b7 Stuck' },
      meta: { kind: 'age', at: Date.parse('2026-11-17T02:09:00Z') },
      tip: 'the valve does not answer',
      note: 'the valve does not answer',
    });
    expect(section(settled).rows[0]).toMatchObject({
      id: '0:Settled',
      lead: { role: 'healthy' },
      title: { text: 'True' },
    });
  });

  it('say which way is good only where the type declares it', () => {
    const rows = section(
      map({ name: text('Pressure'), ok: text('True') }),
      map({ name: text('Ready'), ok: text('False') }),
    ).rows;
    expect(rows.map((row) => (row.lead?.kind === 'status' ? row.lead.role : undefined))).toEqual([
      'info',
      'info',
    ]);
  });

  it('are named by their type, so that one that comes in front changes no other row', () => {
    const check = (name: string) => map({ name: text(name), ok: text('True') });
    const ids = (...names: string[]) => section(...names.map(check)).rows.map((row) => row.id);
    expect(ids('Settled', 'Synced', 'Settled')).toEqual(['0:Settled', '0:Synced', '1:Settled']);
    expect(ids('New', 'Settled', 'Synced', 'Settled').slice(1)).toEqual(
      ids('Settled', 'Synced', 'Settled'),
    );
  });

  it('need a look when a declared one says it does not know', () => {
    expect(
      section(map({ name: text('Settled'), ok: text('Unknown') })).rows[0]?.lead,
    ).toMatchObject({ role: 'attention' });
    expect(section(map({ name: text('Other'), ok: text('Unknown') })).rows[0]?.lead).toMatchObject({
      role: 'info',
    });
  });

  it('keep a reason with no message in reach', () => {
    expect(
      section(map({ name: text('Settled'), ok: text('False'), why: text('Stuck') })).rows[0],
    ).toMatchObject({ note: 'Stuck' });
  });

  it('say in the heading how many are not as they should be, and nothing when all are', () => {
    const settled = (ok: string) => map({ name: text('Settled'), ok: text(ok) });
    expect(
      section(
        settled('False'),
        settled('Unknown'),
        settled('True'),
        map({ name: text('Other'), ok: text('False') }),
      ).meta,
    ).toBe('2 not OK');
    expect(
      section(settled('True'), map({ name: text('Other'), ok: text('False') })),
    ).not.toHaveProperty('meta');
  });

  it('say nothing for what a record does not state', () => {
    expect(section(map({})).rows[0]).toMatchObject({
      lead: { label: '\u2014' },
      title: { kind: 'none' },
    });
  });
});

describe('the conditions of a type whose conditions have no status', () => {
  const without: TypePresentation = {
    statusField: ['phase'],
    statusRoles: { Degraded: 'error' },
    conditionsField: {
      path: ['checks'],
      type: 'name',
      withoutStatus: true,
      reason: 'why',
      message: 'said',
    },
  };
  const read = (checks: Value[]) =>
    derivedSections(
      { provider: 'acme', authority: 'a1', type: 'apps', scope: [], id: 'shop' },
      undefined,
      map({ phase: text('Degraded'), checks: list(checks) }),
      without,
    );

  it('are listed by name with their reason and message, with no verdict or colour of their own', () => {
    const conditions = read([
      map({ name: text('SyncError'), why: text('Denied'), said: text('the apply was refused') }),
    ]).find(({ id }) => id === 'conditions') as DetailListSection;
    expect(conditions.rows).toEqual([
      {
        id: '0:SyncError',
        title: { kind: 'text', text: 'SyncError' },
        detail: 'Denied',
        tip: 'the apply was refused',
        note: 'the apply was refused',
      },
    ]);
    expect(conditions).not.toHaveProperty('meta');
  });

  it('take the status of the record from its status field, and an empty list says nothing of it', () => {
    const [identity, conditions] = read([]);
    expect(identity).toMatchObject({
      rows: expect.arrayContaining([
        expect.objectContaining({
          id: 'status',
          cell: { kind: 'status', label: 'Degraded', role: 'error' },
        }),
      ]) as unknown,
    });
    expect(conditions).toMatchObject({ id: 'conditions', count: 0, rows: [] });
  });
});

describe('what identifies an object in rows that stand', () => {
  it('shows the dots for a covered creation time and a covered status, and no dash, which would say there is none', () => {
    const rows = identity(
      { provider: 'acme', authority: 'a1', type: 'pumps', scope: [], id: 'alpha' },
      undefined,
      map({ made: COVERED, phase: COVERED }),
      { createdField: ['made'], statusField: ['phase'] },
      { kind: 'none' },
    );
    expect(
      rows.kind === 'kv' &&
        rows.rows
          .filter(({ id }) => id === 'age' || id === 'status')
          .map(({ id, cell }) => [id, cell]),
    ).toEqual([
      ['age', HIDDEN_CELL],
      ['status', HIDDEN_CELL],
    ]);
  });
});
