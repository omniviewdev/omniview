import { beforeEach, describe, expect, it, vi } from 'vitest';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { SpanStatusCode } from '@opentelemetry/api';
import { frontendSpanSchema } from '@omniviewdev/runtime';

const ingest = vi.hoisted(() => vi.fn(async (_payload: string) => Promise.resolve()));
vi.mock('@omniviewdev/runtime/api', () => ({ TelemetryClient: { IngestFrontend: ingest } }));

import { ExportResultCode } from '@opentelemetry/core';
import type { ReadableSpan } from '@opentelemetry/sdk-trace';
import { initTracing, shutdownTracing, WailsSpanExporter } from './tracing';

describe('frontend trace bridge', () => {
  beforeEach(async () => {
    await shutdownTracing();
    ingest.mockClear();
  });

  it('exports real span identity and timing without sensitive attributes or errors', async () => {
    const provider = initTracing('test');
    const span = provider.getTracer('test').startSpan('frontend.interaction');
    const identity = span.spanContext();
    span.setAttribute('secret', 'private value');
    span.recordException(new Error('private exception'));
    span.setStatus({ code: SpanStatusCode.ERROR, message: 'private status' });
    span.end();
    await provider.forceFlush();
    expect(ingest).toHaveBeenCalledOnce();
    const payload = JSON.parse(ingest.mock.calls[0][0]);
    expect(payload).toMatchObject({ v: 1, seq: 1, dropped: 0 });
    expect(payload.records[0]).toMatchObject({ kind: 'span', name: 'frontend.interaction', traceId: identity.traceId, spanId: identity.spanId, status: 'error' });
    expect(payload.records[0].startMs).toBeGreaterThan(Date.UTC(2000, 0, 1));
    expect(payload.records[0].endMs).toBeGreaterThanOrEqual(payload.records[0].startMs);
    expect(JSON.stringify(payload)).not.toContain('private');
  });

  it('forwards only valid schema attributes', async () => {
    const provider = initTracing('test');
    const span = provider.getTracer('test').startSpan('frontend.resource.call');
    span.setAttribute('operation', 'get');
    span.setAttribute('plugin_id', 'Invalid/Plugin');
    span.setAttribute('secret', 'token=abc123');
    span.end();
    await provider.forceFlush();
    const payload = JSON.parse(ingest.mock.calls[0][0]);
    expect(payload.records[0].attrs).toEqual({ operation: 'get' });
    expect(JSON.stringify(payload)).not.toContain('abc123');
  });

  it('sends the spans of one export in one envelope', async () => {
    const provider = initTracing('test');
    const tracer = provider.getTracer('test');
    tracer.startSpan('frontend.startup').end();
    tracer.startSpan('frontend.navigation').end();
    await provider.forceFlush();
    expect(ingest).toHaveBeenCalledOnce();
    const payload = JSON.parse(ingest.mock.calls[0][0]);
    expect(payload.records.map((r: { name: string }) => r.name)).toEqual(['frontend.startup', 'frontend.navigation']);
  });

  it('does not forward arbitrary span names', async () => {
    const provider = initTracing('test');
    provider.getTracer('test').startSpan('secret-name').end();
    await provider.forceFlush();
    expect(ingest).not.toHaveBeenCalled();
  });

  it('queues batches past two in flight instead of dropping them', async () => {
    const releases: Array<() => void> = [];
    ingest.mockImplementation(async () => new Promise<void>((resolve) => {
      releases.push(resolve);
    }));
    const exporter = new WailsSpanExporter();
    const provider = initTracing('test');
    const results: number[] = [];
    for (let i = 0; i < 4; i++) {
      const span = provider.getTracer('test').startSpan('frontend.startup');
      span.end();
      exporter.export([span as unknown as ReadableSpan], (r) => results.push(r.code));
    }

    expect(ingest).toHaveBeenCalledTimes(2);
    const flushed = exporter.forceFlush();
    while (releases.length) {
      releases.shift()?.();
      await Promise.resolve();
      await new Promise((r) => setTimeout(r, 0));
    }

    await flushed;
    expect(ingest).toHaveBeenCalledTimes(4);
    expect(results).toEqual([ExportResultCode.SUCCESS, ExportResultCode.SUCCESS, ExportResultCode.SUCCESS, ExportResultCode.SUCCESS]);
    ingest.mockImplementation(async () => Promise.resolve());
  });

  // The Go test TestIngestFrontendAcceptsTheLegacyExporterEnvelope feeds this same fixture to
  // IngestFrontend. Regenerate it with UPDATE_FIXTURES=1.
  it('sends the envelope the host contract fixture holds', async () => {
    const provider = initTracing('test');
    const tracer = provider.getTracer('test');
    for (const name of Object.keys(frontendSpanSchema)) {
      const span = tracer.startSpan(name);
      if (name === 'frontend.resource.call') {
        span.setAttribute('operation', 'get');
        span.setAttribute('outcome', 'success');
        span.setAttribute('plugin_id', 'kubernetes');
      }

      span.end();
    }

    await provider.forceFlush();
    const envelopes = ingest.mock.calls.map((call) => JSON.parse(call[0]) as { v: number; seq: number; sentAtMs: number; dropped: number; records: Array<Record<string, unknown>> });
    const records = envelopes.flatMap((e) => e.records).map((r) => ({
      ...r, traceId: 'TRACE', spanId: 'SPAN', parentSpanId: undefined, startMs: 0, endMs: 0,
    }));
    const actual = JSON.stringify({ v: 1, seq: 1, sentAtMs: 0, dropped: 0, records }, null, 2) + '\n';
    const fixture = resolve(__dirname, '../../../internal/telemetry/testdata/legacy_exporter_envelope.json');
    if (process.env.UPDATE_FIXTURES === '1' || !existsSync(fixture)) {
      mkdirSync(dirname(fixture), { recursive: true });
      writeFileSync(fixture, actual);
    }

    expect(actual).toBe(readFileSync(fixture, 'utf8'));
    expect(records).toHaveLength(Object.keys(frontendSpanSchema).length);
  });
});
