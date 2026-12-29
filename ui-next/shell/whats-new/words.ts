import type { StackBarProps } from '@omniviewdev/kit';
import type { Kind, Platform } from './core/types';

export const KIND: Readonly<Record<Kind, string>> = {
  new: 'New',
  improved: 'Improved',
  changed: 'Changed',
  fixed: 'Fixed',
  removed: 'Removed',
  deprecated: 'Going away',
  security: 'Security',
  known: 'Known issue',
};

type Tone = NonNullable<StackBarProps['parts'][number]['tone']>;
export const TONE: Readonly<Record<Kind, Tone>> = {
  security: 'purple',
  new: 'info',
  improved: 'cyan',
  changed: 'warning',
  fixed: 'success',
  removed: 'error',
  deprecated: 'neutral',
  known: 'neutral',
};

export const PLATFORM: Readonly<Record<Platform, string>> = {
  macos: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

/** The system this window runs on, as change files name it. */
export function platformHere(agent: string = navigator.userAgent): Platform {
  return /mac/iu.test(agent) ? 'macos' : /windows/iu.test(agent) ? 'windows' : 'linux';
}

const NUMBER = new Intl.NumberFormat('en-US');
export const amount = (value: number, unit: string): string =>
  `${NUMBER.format(value)}${unit === '' || unit === '%' ? unit : ` ${unit}`}`;
