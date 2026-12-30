import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { vi, type Mock } from 'vitest';
import type { HomeConnectionRow, HomeFolder } from '../home/Home';
import { homeIdOf } from '../home/homeModel';
import { NOT_SET, set } from './cardTesting';
import type { Folders } from '../../../shell/organization/contracts';
import type { SaidFolderCard } from '../../../shell/organization/types';

// Test support only: nothing in the host imports this file. Folders as Home has them, and a host that takes what is done to them.

export const homeRow = (
  plugin: string,
  key: string,
  name: string,
  app = plugin,
): HomeConnectionRow => ({
  id: homeIdOf(plugin, key),
  plugin,
  key,
  app,
  name,
  identity: connectionIdentity({ plugin, key, name }),
  role: 'healthy',
  word: 'Connected',
});

export const homeFolder = (
  key: string,
  name: string,
  over: Partial<HomeFolder> = {},
): HomeFolder => ({ key, name, icon: 'folder', rows: [], waiting: 0, unlisted: 0, ...over });

export const folderCard = (over: Partial<SaidFolderCard> = {}): SaidFolderCard => ({
  revision: 5,
  name: set('Payments', 3),
  colour: NOT_SET,
  icon: NOT_SET,
  note: NOT_SET,
  owner: NOT_SET,
  links: [],
  ...over,
});

type Mocked = { readonly [K in keyof Folders]: Mock<Folders[K]> };

/** Every change is made. The folder that is followed is the one that a test says. */
export function folderActions(first: SaidFolderCard = folderCard()) {
  let tell: ((answer: SaidFolderCard | undefined) => void) | undefined;
  const saved = async () => Promise.resolve({ kind: 'saved' as const });
  const done = async () => Promise.resolve(true);
  const actions: Mocked = {
    follow: vi.fn<Folders['follow']>((_id, told) => {
      tell = told;
      told(first);
      return () => {
        tell = undefined;
      };
    }),
    card: vi.fn<Folders['card']>(async () => Promise.resolve(first)),
    add: vi.fn<Folders['add']>(saved),
    create: vi.fn<Folders['create']>(saved),
    transfer: vi.fn<Folders['transfer']>(saved),
    save: vi.fn<Folders['save']>(saved),
    put: vi.fn<Folders['put']>(done),
    remove: vi.fn<Folders['remove']>(done),
    drop: vi.fn<Folders['drop']>(done),
    move: vi.fn<Folders['move']>(done),
    undo: vi.fn<Folders['undo']>(async () => Promise.resolve()),
    unsaved: vi.fn<Folders['unsaved']>(),
    undeleted: vi.fn<Folders['undeleted']>(),
    unloaded: vi.fn<Folders['unloaded']>(),
  };
  return {
    ...actions,
    say: (next: SaidFolderCard | undefined): void => {
      tell?.(next);
    },
  };
}
