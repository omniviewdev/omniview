import type { Resolved, ResolvedCondition, ResolvedSnapshot } from '../panel/problems/types';

// What resolved, as the Home and Problems fixtures show it with `?resolved=1`: invented rows and gaps, with no host behind them. `?resolved=gaps` has the gaps alone.

const row = (key: string, label: string, target: string, connection: string, resolved: string, severity: ResolvedCondition['severity'] = 'error'): ResolvedCondition => ({
  key, severity, label, title: `${label}: ${target}.`, source: { id: 'acme', name: 'Acme' }, target, connection, subject: { kind: 'plugin', plugin: 'acme' }, resolved,
});

const ROWS: readonly ResolvedCondition[] = [
  row('a', 'Readiness probe failed', 'checkout-7f9c4d8b6d-x2xqz', 'prod-eu', '02:14 \u2013 02:31 \u00b7 3 times'),
  row('b', 'Volume nearly full', 'search-data', 'prod-eu', 'by 06:40', 'warning'),
  row('c', 'Restarted repeatedly', 'payments-api', 'staging', 'Fri 22:50 \u2013 23:05'),
  row('d', 'Image could not be pulled', 'reporting-cron', 'staging', 'Fri 22:05 \u2013 22:40 \u00b7 2 times'),
  row('e', 'Certificate expires soon', 'ingress-tls', 'prod-eu', 'Fri 19:00 \u2013 21:00', 'warning'),
  row('f', 'Did not start', 'worker-queue', 'prod-eu', 'Fri 19:30 \u2013 20:00'),
];

export function resolvedWorld(kind: string): Resolved {
  const listeners = new Set<() => void>();
  let snapshot: ResolvedSnapshot = {
    rows: kind === 'gaps' ? [] : ROWS,
    total: kind === 'gaps' ? 0 : ROWS.length,
    gaps: [
      { key: 'prod-eu', connection: 'prod-eu', summary: 'Not seen Fri 23:10 \u2013 01:55', spans: ['Fri 23:10 \u2013 01:55'] },
      { key: 'staging', connection: 'staging', summary: 'Not seen 2 times \u00b7 4 h', spans: ['Fri 18:00 \u2013 19:00', 'Fri 23:00 \u2013 02:00'] },
    ],
    since: 'Fri 18:04',
    unseen: 'Not seen 7 h',
    open: false,
  };
  return {
    getSnapshot: () => snapshot,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    setOpen: (open) => {
      snapshot = { ...snapshot, open };
      for (const listener of [...listeners]) {
        listener();
      }
    },
  };
}
