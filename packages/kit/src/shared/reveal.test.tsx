import { render } from '@testing-library/react';
import { expect, it } from 'vitest';
import { DataView } from '../components/DataView';
import { DiffView } from '../components/DiffView';
import { LoadingRegion } from '../components/LoadingRegion';
import { Pending } from '../components/Pending';
import { LoadingBody } from '../components/TimelineList/States';
import reveal from './reveal.module.css';

const LOADING = { kind: 'loading' } as const;
const NONE: readonly string[] = [];
const FOOTER = {
  shown: 0,
  total: { kind: 'exact', value: 0 },
  noun: 'Item',
  plural: 'Items',
} as const;
const END = { state: 'present', label: 'Now' } as const;

it.each([
  [
    'the skeleton of cards',
    <DataView
      key="cards"
      label="Items"
      cards={{ items: NONE, getKey: String, renderCard: () => null }}
      footer={FOOTER}
      state={LOADING}
    />,
    '[role=status]',
  ],
  [
    'the placeholder rows of a table',
    <DataView
      key="table"
      label="Items"
      table={{
        columns: [{ id: 'name', header: 'Name', fit: 'id', cell: () => null }],
        rows: NONE,
        getRowKey: String,
      }}
      footer={FOOTER}
      state={LOADING}
    />,
    'tbody',
  ],
  ['a loading region', <LoadingRegion key="region" label="Items" />, '[role=status]'],
  [
    'the skeleton of a comparison',
    <DiffView key="diff" state="loading" before={END} after={END} />,
    '[role=status]',
  ],
  [
    'the skeleton of a timeline',
    <LoadingBody key="timeline" nouns={{ noun: 'change', plural: 'changes' }} />,
    '[role=status]',
  ],
  ['a pending word', <Pending key="word">Reading…</Pending>, '[data-ov-part=pending]'],
])('%s is drawn after the one delay, with the one fade', (_name, element, selector) => {
  expect(render(element).container.querySelector(selector)?.classList).toContain(reveal.reveal);
});
