import { tip } from '@omniviewdev/kit';
import type { Environment } from './organization/types';

const DOUBT = 'It may not be this system any more';
const UNREAD = 'Whether it is production cannot be read now';

/** What to point at the word of an environment tells, where the word may not hold. */
export const doubtTip = ({ word, doubt }: Environment) =>
  doubt === undefined ? {} : tip(`${word}\n${doubt === 'unread' ? UNREAD : DOUBT}`);
