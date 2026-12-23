/**
 * The two log stores on the same lines: `openSignalLogs` (a signals session) and `openLogSession` (log contract v2), each fed 10,000 lines in 100 payloads through the real bindings and `Events` API and read in batches of 1,000. It times what the window does
 * with a line, not a screen.
 */
import { openLogSession } from '@omniviewdev/runtime/ui/v2';
import type { LogSession } from '@omniviewdev/runtime/ui/v2';
import { describe } from 'vitest';
import { openSignalLogs } from '../../packages/omniviewdev-runtime/src/signals/logs';

import { screenBench } from './harness/bench';
import { emit, handle } from './harness/backend';
import { waitFor } from './harness/dom';

const PAYLOADS = 100;
const LINES = 100;
const text = (line: number) => `line ${String(line)} of the source, long enough to be a line of a log`;

async function readAll(session: LogSession): Promise<void> {
  let read = 0;
  await waitFor(() => {
    read += session.read(1000).lines.length;
    return read === PAYLOADS * LINES;
  }, { label: 'every line read' });
}

describe('log stores on the same lines', () => {
  let opened = '';
  handle('signals/desktop/service.ListSessions', () => []);
  handle('signals/desktop/service.Open', (request: string) => {
    opened = (JSON.parse(request) as { session: string }).session;
    return { key: '' };
  });
  handle('logsv2/servicewrapper.CreateSession', () => ({ status: 'active', sources: [], replay_markers: false }));

  screenBench('signals: take in and read 10,000 lines', async () => {
    opened = '';
    const session = openSignalLogs({ plugin: 'bench', connection: 'c', signal: 'bench.logs' });
    await waitFor(() => opened !== '', { label: 'the call' });
    for (let payload = 0; payload < PAYLOADS; payload++) {
      const at = Array.from({ length: LINES }, (_, row) => (row === 0 ? 1_800_000_000_000_000 : 1000));
      emit(`signals/${opened}`, JSON.stringify({
        seq: payload + 1,
        type: 'rows',
        frames: [{
          k: 'logs', v: [1, 0], r: LINES,
          f: [
            { n: 'time', t: 'time', d: at },
            { n: 'body', t: 'string', v: Array.from({ length: LINES }, (_, row) => text(payload * LINES + row)) },
            { n: 'severity', t: 'enum', v: Array.from({ length: LINES }, () => 3) },
            { n: 'source', t: 'source', v: Array.from({ length: LINES }, () => 1) },
            { n: 'origin', t: 'enum', v: Array.from({ length: LINES }, () => 1) },
            { n: 'replay', t: 'bool', v: Array.from({ length: LINES }, () => false) },
          ],
          m: { status: 'ok', source: { pluginId: 'bench', connectionId: 'c' }, sources: payload === 0 ? [{ n: 1, id: 'main', subject: 0 }] : [], seq: payload + 1 },
        }],
      }));
    }
    await readAll(session);
    await session.close();
  });

  screenBench('log contract v2: take in and read 10,000 lines', async () => {
    const session = openLogSession({ plugin: 'bench', connection: 'c', origins: [{ resourceKey: 'k', resourceId: 'r' }] });
    for (let payload = 0; payload < PAYLOADS; payload++) {
      emit(`core/logs2/lines/${session.id}`, JSON.stringify({
        seq: payload + 1,
        ...(payload === 0 ? { sources: [{ n: 1, id: 'main', label: 'main' }] } : {}),
        lines: Array.from({ length: LINES }, (_, row) => ({ n: 1, ts: 1_800_000_000_000_000 + (payload * LINES + row) * 1000, text: text(payload * LINES + row), level: 3 })),
      }));
    }
    await readAll(session);
    await session.close();
  });
});
