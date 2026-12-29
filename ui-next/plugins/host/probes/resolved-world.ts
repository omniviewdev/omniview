import type {
  Resolved as Entry,
  ResolvedAnswer,
} from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/history/models';
import { createHostProblems } from '../problems/store';
import { type HostProblems } from '../../../shell/panel/problems/hostProblems';
import { fakeProblemsService } from '../problems/testing';

// What resolved, as the Home and Problems fixtures show it with `?resolved=1`: invented rows and gaps over the tests' fake host. `?resolved=gaps` has the gaps alone.

const at = (days: number, hours: number, minutes: number): string => {
  const day = new Date();
  day.setDate(day.getDate() - days);
  day.setHours(hours, minutes, 0, 0);
  return day.toISOString();
};

const entry = (
  id: string,
  label: string,
  target: string,
  connection: string,
  from: string,
  to: string,
  times = 1,
  severity = 'error',
): Entry => ({
  row: {
    id,
    source: 'alerts',
    key: id,
    severity,
    label,
    title: `${label}: ${target}.`,
    sourceName: 'Acme',
    targetName: target,
    subject: { kind: 'connection', plugin: 'acme', connection },
    firstSeen: from,
    lastSeen: from,
    count: times,
    state: '',
  },
  at: to,
  times,
});

export function resolvedWorld(kind: string): HostProblems {
  const service = fakeProblemsService();
  const rows =
    kind === 'gaps'
      ? []
      : [
          entry(
            'a',
            'Readiness probe failed',
            'checkout-7f9c4d8b6d-x2xqz',
            'prod-eu',
            at(0, 2, 14),
            at(0, 2, 31),
            3,
          ),
          entry(
            'b',
            'Volume nearly full',
            'search-data',
            'prod-eu',
            at(0, 4, 2),
            at(0, 4, 40),
            1,
            'warning',
          ),
          entry(
            'c',
            'Restarted repeatedly',
            'payments-api',
            'staging',
            at(1, 22, 50),
            at(1, 23, 5),
          ),
          entry(
            'd',
            'Image could not be pulled',
            'reporting-cron',
            'staging',
            at(1, 22, 5),
            at(1, 22, 40),
            2,
          ),
          entry(
            'e',
            'Certificate expires soon',
            'ingress-tls',
            'prod-eu',
            at(1, 19, 0),
            at(1, 21, 0),
            1,
            'warning',
          ),
          entry('f', 'Did not start', 'worker-queue', 'prod-eu', at(1, 19, 30), at(1, 20, 0)),
        ];
  const gaps: ResolvedAnswer['gaps'] = [
    {
      plugin: 'acme',
      connection: 'prod-eu',
      gaps: [{ from: at(1, 23, 10), to: at(0, 1, 55), why: 'asleep' }],
    },
    {
      plugin: 'acme',
      connection: 'staging',
      gaps: [
        { from: at(1, 18, 0), to: at(1, 19, 0), why: 'asleep' },
        { from: at(1, 23, 0), to: at(0, 2, 0), why: 'asleep' },
      ],
    },
  ];
  service.resolves({ rows, gaps, since: at(1, 18, 4) });
  const host = createHostProblems(
    service.api,
    () => 'Acme',
    (_plugin, connection) => connection,
  );
  host.attach();
  return host;
}
