import { Disclosure, EmptyState, ErrorBody, LoadingBody, Sheet, Stack } from '@omniviewdev/kit';
import { useContext, useEffect, useState } from 'react';
import { PrivacyActionsContext } from './privacyActions';
import styles from './SentLedger.module.css';

/** One payload the upload endpoint accepted: the signal, when, and the request body as OTLP/JSON. */
type SentPayload = { readonly signal: string; readonly time: string; readonly body: unknown };

/** The payloads of one day, by signal. */
type SentDay = {
  readonly day: string;
  readonly signals: ReadonlyArray<{
    readonly signal: string;
    readonly payloads: readonly SentPayload[];
  }>;
};

/** Reads the ledger's JSON lines. A line that is not a payload is skipped: the ledger is a file on disk. */
export function parseSent(text: string): SentPayload[] {
  const payloads: SentPayload[] = [];
  for (const line of text.split('\n')) {
    if (line === '') {
      continue;
    }

    try {
      const value: unknown = JSON.parse(line);
      if (
        typeof value === 'object' &&
        value !== null &&
        'signal' in value &&
        'time' in value &&
        'body' in value &&
        typeof value.signal === 'string' &&
        typeof value.time === 'string'
      ) {
        payloads.push({ signal: value.signal, time: value.time, body: value.body });
      }
    } catch {
      // A damaged line is not shown.
    }
  }

  return payloads;
}

/** Groups payloads by UTC day, newest day first, and by signal inside a day; payloads stay oldest first. */
export function groupSent(payloads: readonly SentPayload[]): SentDay[] {
  const days = new Map<string, Map<string, SentPayload[]>>();
  for (const payload of payloads) {
    const day = payload.time.slice(0, 10);
    const signals = days.get(day) ?? new Map<string, SentPayload[]>();
    signals.set(payload.signal, [...(signals.get(payload.signal) ?? []), payload]);
    days.set(day, signals);
  }

  return [...days.entries()]
    .toSorted(([a], [b]) => b.localeCompare(a))
    .map(([day, signals]) => ({
      day,
      signals: [...signals.entries()].map(([signal, items]) => ({ signal, payloads: items })),
    }));
}

function PayloadRow({ payload }: { readonly payload: SentPayload }) {
  const [open, setOpen] = useState(false);
  return (
    <Disclosure title={payload.time.slice(11, 19)} level={4} open={open} onOpenChange={setOpen}>
      <pre className={styles.json} aria-label="Payload as sent" data-ov-selectable="">
        {JSON.stringify(payload.body, null, 2)}
      </pre>
    </Disclosure>
  );
}

/** The ledger, read when the sheet opens: what left this machine in the last week, as the endpoint accepted it. */
export function SentSheet({ onClose }: { readonly onClose: () => void }) {
  const actions = useContext(PrivacyActionsContext);
  // Each read is an attempt; an answer that belongs to an earlier attempt, or comes after the sheet closed, is dropped.
  const [attempt, setAttempt] = useState(0);
  const [answer, setAnswer] = useState<{
    readonly attempt: number;
    readonly text: string | undefined;
  }>();
  useEffect(() => {
    let live = true;
    actions.sent().then(
      (text) => {
        if (live) {
          setAnswer({ attempt, text });
        }
      },
      () => {
        if (live) {
          setAnswer({ attempt, text: undefined });
        }
      },
    );
    return () => {
      live = false;
    };
  }, [actions, attempt]);

  const current = answer?.attempt === attempt ? answer : undefined;
  const days = current?.text === undefined ? [] : groupSent(parseSent(current.text));
  return (
    <Sheet
      title="What’s been sent"
      meta="Everything the last week’s uploads carried, as the server accepted it."
      size="wide"
      icon="file-text"
      onClose={onClose}
      data-settings-part="sent"
    >
      {current === undefined ? (
        <LoadingBody label="what has been sent" columns={1} />
      ) : current.text === undefined ? (
        <ErrorBody
          title="Couldn’t load what has been sent"
          onRetry={() => {
            setAttempt((count) => count + 1);
          }}
        />
      ) : days.length === 0 ? (
        <EmptyState
          icon="file-text"
          title="No diagnostics have been sent"
          hint="Omniview shares no diagnostics until you choose a level that uploads."
          compact
        />
      ) : (
        <Stack gap={8}>
          {days.map(({ day, signals }) => (
            <Disclosure
              key={day}
              title={day}
              count={signals.reduce((n, s) => n + s.payloads.length, 0)}
              defaultOpen={day === days[0]?.day}
            >
              <Stack gap={4}>
                {signals.map(({ signal, payloads }) => (
                  <Disclosure key={signal} title={signal} count={payloads.length} level={4}>
                    <Stack gap={4}>
                      {payloads.map((payload, index) => (
                        <PayloadRow key={`${payload.time}-${index}`} payload={payload} />
                      ))}
                    </Stack>
                  </Disclosure>
                ))}
              </Stack>
            </Disclosure>
          ))}
        </Stack>
      )}
    </Sheet>
  );
}
