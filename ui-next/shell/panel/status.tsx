import { createContext, useContext, useMemo, useState, type ReactNode } from 'react';
import styles from '../StatusBar.module.css';

// The place in the status bar where the session with the keyboard says how it stands. The bar draws it empty; the body of the session draws in it, so the numbers of a log that runs draw nothing but themselves.

type Seat = {
  readonly element: Element | null;
  readonly attach: (element: Element | null) => void;
};

const SeatContext = createContext<Seat | null>(null);

export function StatusSeatProvider({ children }: { readonly children: ReactNode }) {
  const [element, attach] = useState<Element | null>(null);
  const seat = useMemo(() => ({ element, attach }), [element]);
  return <SeatContext value={seat}>{children}</SeatContext>;
}

/** The element a session draws its state in, while it is the one that speaks; `null` for any other and where there is no bar. */
export function useStatusSeat(speaks: boolean): Element | null {
  const seat = useContext(SeatContext);
  return speaks ? (seat?.element ?? null) : null;
}

/** The place itself, for the status bar. */
export function StatusSeat() {
  const seat = useContext(SeatContext);
  return <div ref={seat?.attach} className={styles.session} data-shell-part="sessionStatus" />;
}
