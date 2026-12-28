import { recordFrontendSpan } from './telemetry/frontendSpans';

export function recordLogAnomaly(kind: 'subscription_failure' | 'unmatched_receiver') {
  const now = Date.now();
  recordFrontendSpan('frontend.event.anomaly', { family: 'logs', kind }, now, now, false);
}

/** Normalize scalar and emit-argument-array Wails payloads. */
export function decodePayload(data: unknown): unknown {
  const value =
    Array.isArray(data) && data.length === 1 && typeof data[0] === 'string' ? data[0] : data;
  return typeof value === 'string' ? JSON.parse(value) : value;
}
