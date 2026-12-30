import { timeText } from '@omniviewdev/kit';

/** The tip of a start: the date and the time with its seconds. A time that is not a time has none. */
export const stampOf = (at: number): string => timeText(at, 'datetime');
