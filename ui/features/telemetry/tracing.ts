import { BatchSpanProcessor, TracerProvider, type ReadableSpan, type SpanExporter } from '@opentelemetry/sdk-trace';
import { resourceFromAttributes } from '@opentelemetry/resources';
import { trace, propagation, SpanStatusCode, type HrTime } from '@opentelemetry/api';
import { ExportResultCode, W3CTraceContextPropagator, type ExportResult } from '@opentelemetry/core';
import { TelemetryClient } from '@omniviewdev/runtime/api';
import { frontendSpanSchema, sanitizeFrontendAttributes, type FrontendSpanName } from '@omniviewdev/runtime';

let provider: TracerProvider | null = null;

// One envelope holds at most this many spans (the host's TelemetryBinding.IngestFrontend takes a
// version 1 envelope of records; see internal/telemetry/frontend_ingest.go).
const MAX_BATCH = 200;
const ENVELOPE_VERSION = 1;

const epochMs = (t: HrTime): number => t[0] * 1000 + t[1] / 1e6;

const spanStatus = (code: SpanStatusCode): 'ok' | 'error' | 'unset' =>
  code === SpanStatusCode.ERROR ? 'error' : code === SpanStatusCode.OK ? 'ok' : 'unset';

// At most this many envelopes go to the host at once; it takes a couple at a time. Batches past
// that wait their turn (forceFlush can hand over several at once), up to MAX_WAITING.
const MAX_IN_FLIGHT = 2;
const MAX_WAITING = 32;

type Envelope = { readonly records: readonly unknown[]; readonly done: (result: ExportResult) => void };

// Forward only spans and attributes defined in the frontend span schema, batched into one
// IngestFrontend envelope per export.
export class WailsSpanExporter implements SpanExporter {
  private readonly pending = new Set<Promise<void>>();
  private readonly waiting: Envelope[] = [];
  private idle: Array<() => void> = [];
  private seq = 0;

  export(spans: ReadableSpan[], done: (result: ExportResult) => void): void {
    const records = spans.filter((span) => Object.hasOwn(frontendSpanSchema, span.name)).slice(0, MAX_BATCH).map((span) => ({
      kind: 'span',
      name: span.name,
      traceId: span.spanContext().traceId,
      spanId: span.spanContext().spanId,
      parentSpanId: span.parentSpanContext?.spanId,
      startMs: epochMs(span.startTime),
      endMs: epochMs(span.endTime),
      status: spanStatus(span.status.code),
      attrs: sanitizeFrontendAttributes(span.name as FrontendSpanName, span.attributes),
    }));
    if (!records.length) {
      done({ code: ExportResultCode.SUCCESS });
      return;
    }

    if (this.pending.size < MAX_IN_FLIGHT) {
      this.send({ records, done });
      return;
    }

    if (this.waiting.length >= MAX_WAITING) {
      done({ code: ExportResultCode.FAILED });
      return;
    }

    this.waiting.push({ records, done });
  }

  async forceFlush(): Promise<void> {
    if (this.pending.size === 0 && this.waiting.length === 0) {
      return;
    }

    await new Promise<void>((resolve) => {
      this.idle.push(resolve);
    });
  }

  async shutdown(): Promise<void> {
    await this.forceFlush();
  }

  private send({ records, done }: Envelope): void {
    const payload = { v: ENVELOPE_VERSION, seq: ++this.seq, sentAtMs: Date.now(), dropped: 0, records };
    const request = TelemetryClient.IngestFrontend(JSON.stringify(payload)).then(
      () => {
        done({ code: ExportResultCode.SUCCESS });
      },
      () => {
        done({ code: ExportResultCode.FAILED });
      },
    ).finally(() => {
      this.pending.delete(request);
      const next = this.waiting.shift();
      if (next) {
        this.send(next);
      } else if (this.pending.size === 0) {
        const idle = this.idle;
        this.idle = [];
        for (const resolve of idle) {
          resolve();
        }
      }
    });
    this.pending.add(request);
  }
}

export function initTracing(appVersion: string): TracerProvider {
  if (provider) {
    return provider;
  }

  provider = new TracerProvider({
    resource: resourceFromAttributes({ 'service.name': 'omniview-frontend', 'service.version': appVersion }),
    spanProcessors: [new BatchSpanProcessor({ exporter: new WailsSpanExporter(), maxExportBatchSize: MAX_BATCH })],
  });
  trace.setGlobalTracerProvider(provider);
  propagation.setGlobalPropagator(new W3CTraceContextPropagator());
  return provider;
}

export function getTracerProvider(): TracerProvider | null {
  return provider; 
}

export async function shutdownTracing(): Promise<void> {
  if (!provider) {
    return;
  }

  try {
    await provider.shutdown(); 
  } finally {
    trace.disable();
    propagation.disable();
    provider = null;
  }
}
