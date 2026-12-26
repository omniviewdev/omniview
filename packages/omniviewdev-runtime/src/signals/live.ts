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
  readonly asked: number;
  /** A reader of live values has come, which asks this often; what it returns says that it has gone. */
  readonly onReading: ((intervalMs: number) => () => void) | undefined;
}

const Live = createContext<Scope>({ cadence: 'normal', asked: 0, onReading: undefined });

export interface LiveSignalsScopeProps {
  readonly cadence: LiveCadence;
  /** How often a person has asked for the values: each time it grows while the choice is `off`, what is read below is read once. */
  readonly asked?: number | undefined;
  /** Told of each reader of live values below and how often it asks, whatever the choice: a page that has one shows the choice. Keep it the same function. */
  readonly onReading?: ((intervalMs: number) => () => void) | undefined;
  readonly children?: Drawn;
}

export function LiveSignalsScope({ cadence, asked = 0, onReading, children }: LiveSignalsScopeProps): Drawn {
  const scope = useMemo(() => ({ cadence, asked, onReading }), [cadence, asked, onReading]);
  return createElement(Live, { value: scope }, children);
}

/** The interval of a read that repeats, under a choice. A table and the query it makes both ask, and ask the same. */
export function paced(intervalMs: number, cadence: LiveCadence): number {
  return cadence === 'slower' ? Math.max(SLOWER_MS, intervalMs) : intervalMs;
}

/** The choice and how often the values were asked for, for a reader that says how often it reads values again and again, or nothing when it does not. */
export function useLiveSignals(intervalMs: number | undefined): Pick<Scope, 'cadence' | 'asked'> {
  const { cadence, asked, onReading } = useContext(Live);
  useEffect(() => (intervalMs === undefined ? undefined : onReading?.(intervalMs)), [intervalMs, onReading]);
  return { cadence, asked };
}
