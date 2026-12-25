/**
 * The person's choice of how live the values of signals are, and the pages that have any. The host says the choice to everything it draws and, around a page, hears whether the page reads values again and again; the hooks that do
 * take the choice from here. Outside a scope the choice is `normal`.
 */

import type { StackProps } from '@omniviewdev/kit';
import { createContext, createElement, useContext, useEffect, useMemo } from 'react';

/** What a scope draws: the kit's word for it, since the plugin entry's declarations import no other library's. */
type Drawn = StackProps['children'];

/** `slower` reads no more often than every minute; `off` watches nothing. */
export type LiveCadence = 'normal' | 'slower' | 'off';

const SLOWER_MS = 60_000;

interface Scope {
  readonly cadence: LiveCadence;
  /** A reader of live values has come; what it returns says that it has gone. */
  readonly onReading: (() => () => void) | undefined;
}

const Live = createContext<Scope>({ cadence: 'normal', onReading: undefined });

export interface LiveSignalsScopeProps {
  readonly cadence: LiveCadence;
  /** Told of each reader of live values below, whatever the choice: a page that has one shows the choice. Keep it the same function. */
  readonly onReading?: (() => () => void) | undefined;
  readonly children?: Drawn;
}

export function LiveSignalsScope({ cadence, onReading, children }: LiveSignalsScopeProps): Drawn {
  const scope = useMemo(() => ({ cadence, onReading }), [cadence, onReading]);
  return createElement(Live, { value: scope }, children);
}

/** The interval of a read that repeats, under a choice. A table and the query it makes both ask, and ask the same. */
export function paced(intervalMs: number, cadence: LiveCadence): number {
  return cadence === 'slower' ? Math.max(SLOWER_MS, intervalMs) : intervalMs;
}

/** The choice, for a reader that says whether it reads values again and again. */
export function useLiveSignals(repeats: boolean): LiveCadence {
  const { cadence, onReading } = useContext(Live);
  useEffect(() => (repeats ? onReading?.() : undefined), [repeats, onReading]);
  return cadence;
}
