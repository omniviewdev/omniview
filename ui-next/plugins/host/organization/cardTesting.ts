import { vi } from 'vitest';
import type { OrganizationStore } from '../../../shell/organization/contracts';
import type {
  CardResult,
  SaidCard,
  SaidField,
  SaidFolderCard,
} from '../../../shell/organization/types';

// Test support only: nothing in the host imports this file. A card as the host says it, and a host that keeps one.

export const NOT_SET: SaidField = { set: false, value: '', revision: 0 };

/** A field that a person set, at 14:02 of the day that the tests are in. */
export const set = (value: string, revision = 1, over: Partial<SaidField> = {}): SaidField => ({
  set: true,
  value,
  revision,
  by: 'person',
  at: '2026-12-28T14:02:00',
  ...over,
});

export const card = (over: Partial<SaidCard> = {}): SaidCard => ({
  revision: 5,
  owner: NOT_SET,
  note: NOT_SET,
  environment: NOT_SET,
  criticality: NOT_SET,
  favourite: NOT_SET,
  tags: [],
  links: [],
  words: [
    { id: 'production', label: 'Production', production: true },
    { id: 'staging', label: 'Staging', production: false },
  ],
  ...over,
});

/** The calls of the organization that a card makes, over a card that a test speaks for. */
export function cardHost(first: SaidCard = card()) {
  let now: SaidCard | undefined = first;
  let tell: ((answer: SaidCard | undefined) => void) | undefined;
  return {
    followCard: vi.fn<OrganizationStore['followCard']>((_plugin, _key, told) => {
      tell = told;
      if (now !== undefined) {
        told(now);
      }

      return () => {
        tell = undefined;
      };
    }),
    card: vi.fn<OrganizationStore['card']>(async () => Promise.resolve(now ?? card())),
    change: vi.fn<OrganizationStore['change']>(async (): Promise<CardResult> =>
      Promise.resolve({ revision: 9 }),
    ),
    undo: vi.fn<OrganizationStore['undo']>(async () => Promise.resolve({ revision: 10 })),
    /** The host tells the card anew. */
    say: (next: SaidCard | undefined): void => {
      now = next;
      tell?.(next);
    },
    followed: (): boolean => tell !== undefined,
  };
}

/** The calls of a card alone, for a host whose card a test does not speak for. */
export function cardCalls() {
  const { followCard, card: one, change, undo } = cardHost();
  const folder = vi.fn<OrganizationStore['folder']>(async (): Promise<SaidFolderCard> =>
    Promise.resolve({
      revision: 5,
      name: set('Folder'),
      colour: NOT_SET,
      icon: NOT_SET,
      note: NOT_SET,
      owner: NOT_SET,
      links: [],
    }),
  );
  const followFolder = vi.fn<OrganizationStore['followFolder']>(() => () => undefined);
  return { followCard, card: one, change, undo, folder, followFolder };
}

/** What the host rejects a call with. */
export const refusal = (detail: string, code = 'INVALID_REQUEST'): Error =>
  new Error(JSON.stringify({ code, title: '', message: detail }));
