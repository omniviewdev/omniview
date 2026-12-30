import { MOVES_SLOT, type WindowStorageOptions } from '../../../shell/session';
import type { SeenMove, SeenMoves } from './api';

// What this window had told of the moves of its connections, kept in a slot of its own beside its session, so that a window that was closed while another one answered a move says so
// once when it comes back with that connection's pages.

const readOne = (value: unknown): SeenMove | undefined => {
  if (typeof value !== 'object' || value === null || !('seen' in value) || typeof value.seen !== 'string') {
    return undefined;
  }

  return {
    seen: value.seen,
    at: 'at' in value && typeof value.at === 'string' ? value.at : undefined,
    ...('account' in value && value.account === true ? { account: true as const } : {}),
  };
};

/** `made` says that another window made this one (its tabs came from there): it has nothing to tell of what that one saw, and keeps what it lists as seen from the start. */
export function windowSeenMoves({ client, name }: WindowStorageOptions, made: boolean): SeenMoves {
  return {
    read: async () => {
      try {
        const text = (await client.GetState(await name()))[MOVES_SLOT];
        const parsed: unknown = text === undefined || text === '' ? {} : JSON.parse(text);
        if (typeof parsed !== 'object' || parsed === null) {
          return undefined;
        }

        return {
          made,
          seen: Object.fromEntries(Object.entries(parsed).flatMap(([id, value]) => {
            const one = readOne(value);
            return one === undefined ? [] : [[id, one]];
          })),
        };
      } catch (error) {
        console.warn('[moves] what this window had seen of its connections could not be read', error);
        return undefined;
      }
    },
    write: (seen) => {
      void name().then(async (own) => client.SaveState(own, MOVES_SLOT, JSON.stringify(seen))).catch((error: unknown) => {
        console.warn('[moves] what this window has seen of its connections could not be saved', error);
      });
    },
  };
}
