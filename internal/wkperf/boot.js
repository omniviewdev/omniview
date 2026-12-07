((inspectorRequested, hostStatus) => {
  if (window.__omniviewWKPerf) return;
  const prefix = 'github.com/omniviewdev/omniview/internal/wkperf.Service.';
  const wailsMeasureName = /^(wails\.bridge\.(?:serialize|fetch|receive-json|parse-json|receive-text)):([A-Za-z0-9_-]{21})$/;
  const timeOrigin = performance.timeOrigin;
  const documentID = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
  const queue = [];
  let call;
  let startupAnchor;
  let attached = false;
  let sequence = 0;
  let flushInFlight;
  let runInFlight = false;
  let wailsTraceState;
  let flushTimer;
  let dropped = 0;
  let firstDropTS;

  function event(stage, phase, tx, detail, ts = performance.now()) {
    if (queue.length === 4096) {
      if (!dropped) firstDropTS = ts;
      dropped++;
      return;
    }
    queue.push({ stage, phase, tx, detail, ts, document: documentID, timeOrigin });
    if (call && flushTimer === undefined && !runInFlight && !wailsTraceState) {
      flushTimer = setTimeout(() => {
        flushTimer = undefined;
        flush().catch(error => console.error('wkperf flush failed', error));
      }, 100);
    }
  }

  function mark(stage, detail) {
    event(stage, 'mark', undefined, detail);
  }

  async function flush() {
    if (!call) throw new Error('wkperf runtime not attached');
    if (wailsTraceState === 'collecting') throw new Error('cannot flush during a Wails trace workload');
    if (flushInFlight) await flushInFlight;
    if (!queue.length) return;
    if (flushInFlight) return flush();
    flushInFlight = (async () => {
      while (queue.length) {
        const batch = queue.slice(0, 256);
        await call(prefix + 'Record', batch);
        queue.splice(0, batch.length);
        if (dropped) {
          queue.push({
            stage: 'js.queue.overflow', phase: 'mark', detail: { dropped },
            ts: firstDropTS, document: documentID, timeOrigin,
          });
          dropped = 0;
        }
      }
    })();
    try {
      await flushInFlight;
    } finally {
      flushInFlight = undefined;
    }
  }

  async function echo(request, responseBytes, anchor) {
    const tx = `${documentID}-${++sequence}`;
    const detail = anchor ? { calibration: 1 } : undefined;
    const jsSend = performance.now();
    try {
      const response = await call(prefix + 'Echo', tx, request, responseBytes);
      const jsReceive = performance.now();
      if (response.tx !== tx || response.payload.length !== responseBytes) throw new Error('wkperf response mismatch');
      event('bridge.js.call', 'begin', tx, detail, jsSend);
      event('bridge.js.call', 'end', tx, undefined, jsReceive);
      if (anchor) {
        event('clock.anchor', 'mark', tx, {
          jsSend, jsReceive, goTs: response.ts, goClock: response.clock, goUnit: response.unit, timeOrigin,
        }, jsReceive);
      }
    } catch (error) {
      event('bridge.js.call', 'begin', tx, detail, jsSend);
      event('bridge.js.call', 'end', tx, { failed: 1 });
      throw error;
    }
  }

  function markWebKitClock() {
    if (typeof console.timeStamp !== 'function') return;
    const tx = `${documentID}-webkit-${++sequence}`;
    const label = `wkperf.clock.${tx}`;
    const jsBefore = performance.now();
    console.timeStamp(label);
    const jsAfter = performance.now();
    event('webkit.clock.anchor', 'mark', tx, { jsBefore, jsAfter }, jsAfter);
    return tx;
  }

  async function runBridge({ iterations = 10, requestBytes = 0, responseBytes = 0 } = {}) {
    if (!call) throw new Error('wkperf runtime not attached');
    if (runInFlight || wailsTraceState) throw new Error('wkperf bridge probe already running');
    if (!Number.isInteger(iterations) || iterations < 1 || iterations > 1000 ||
      ![requestBytes, responseBytes].every(n => Number.isInteger(n) && n >= 0 && n <= 1048576)) {
      throw new Error('invalid wkperf bridge options');
    }
    clearTimeout(flushTimer);
    flushTimer = undefined;
    runInFlight = true;
    try {
      await startupAnchor;
      await flush();
      await echo('', 0, true);
      markWebKitClock();
      const request = 'x'.repeat(requestBytes);
      for (let i = 0; i < iterations; i++) await echo(request, responseBytes, false);
      markWebKitClock();
      await echo('', 0, true);
      return { iterations, requestBytes, responseBytes };
    } finally {
      runInFlight = false;
      await flush();
    }
  }

  async function traceWailsCalls(asyncWorkload) {
    if (typeof asyncWorkload !== 'function') throw new TypeError('expected a Wails trace workload function');
    if (!call) throw new Error('wkperf runtime not attached');
    if (runInFlight || wailsTraceState) throw new Error('wkperf bridge probe already running');
    if (!globalThis.PerformanceObserver?.supportedEntryTypes?.includes('measure')) {
      await asyncWorkload();
      return { status: 'unsupported', stages: 0, droppedStages: 0 };
    }

    clearTimeout(flushTimer);
    flushTimer = undefined;
    wailsTraceState = 'preparing';
    const samples = [];
    let droppedStages = 0;
    let stages = 0;
    let failed = false;
    try {
      await startupAnchor;
      await flush();

      const started = performance.now();
      const collect = entries => {
        for (const entry of entries) {
          const match = wailsMeasureName.exec(entry.name);
          const begin = entry.startTime;
          const duration = entry.duration;
          if (entry.entryType !== 'measure' || !match || !Number.isFinite(begin) || begin < started ||
              !Number.isFinite(duration) || duration < 0 || !Number.isFinite(begin + duration)) continue;
          if (samples.length === 1024) {
            droppedStages++;
            continue;
          }
          samples.push({ stage: match[1], tx: match[2], begin, end: begin + duration });
        }
      };
      const observer = new PerformanceObserver(entries => collect(entries.getEntries()));
      const hadFlag = Object.prototype.hasOwnProperty.call(window, '__wailsBridgeTrace');
      const previousFlag = window.__wailsBridgeTrace;
      observer.observe({ type: 'measure' });
      try {
        wailsTraceState = 'collecting';
        window.__wailsBridgeTrace = true;
        await asyncWorkload();
      } finally {
        const ended = performance.now();
        if (hadFlag) window.__wailsBridgeTrace = previousFlag;
        else delete window.__wailsBridgeTrace;
        collect(observer.takeRecords());
        observer.disconnect();
        for (const sample of samples) {
          if (sample.end > ended) continue;
          event(sample.stage, 'begin', sample.tx, undefined, sample.begin);
          event(sample.stage, 'end', sample.tx, undefined, sample.end);
          stages++;
        }
      }
    } catch (error) {
      failed = true;
      throw error;
    } finally {
      wailsTraceState = undefined;
      try {
        await flush();
      } catch (error) {
        if (!failed) throw error;
        console.error('wkperf Wails trace flush failed', error);
      }
    }
    return { status: stages > 0 ? 'observed' : 'no-stages-observed', stages, droppedStages };
  }

  function attach(bindingCall) {
    if (call) return;
    call = bindingCall;
    mark('js.runtime.attached');
    // Calibrate startup without waiting for (or holding up) initial rendering.
    startupAnchor = echo('', 0, true).then(() => {
      attached = true;
    }, error => console.error('wkperf startup anchor failed', error));
    if (inspectorRequested) {
      if (markWebKitClock()) {
        setInterval(markWebKitClock, 250);
      } else {
        mark('webkit.clock.unsupported');
      }
    }
    window.addEventListener('pagehide', () => {
      flush().catch(error => console.error('wkperf final flush failed', error));
    }, { once: true });
  }

  // What the window's profiling indicator shows (ui-next/perf/WkPerfIndicator.tsx): where the host writes the trace and where its profiling listener is, and whether the native Inspector was requested.
  const status = Object.freeze({
    trace: typeof hostStatus?.trace === 'string' ? hostStatus.trace : '',
    listener: typeof hostStatus?.listener === 'string' ? hostStatus.listener : '',
    inspector: inspectorRequested === true,
  });
  window.__omniviewWKPerf = Object.freeze({
    status,
    get attached() { return attached; },
    mark,
    markWebKitClock,
    attach,
    runBridge,
    traceWailsCalls,
    flush,
  });
  mark('js.head.inline');
  document.addEventListener('DOMContentLoaded', () => mark('js.dom.content.loaded'), { once: true });
  window.addEventListener('load', () => {
    mark('js.window.load');
    requestAnimationFrame(() => {
      mark('js.raf.after.load');
      requestAnimationFrame(() => mark('js.raf.second.after.load'));
    });
  }, { once: true });
  if (globalThis.PerformanceObserver?.supportedEntryTypes?.includes('paint')) {
    new PerformanceObserver(list => {
      for (const entry of list.getEntries()) {
        if (entry.name === 'first-paint' || entry.name === 'first-contentful-paint') {
          event(`js.paint.${entry.name}`, 'mark', undefined, undefined, entry.startTime);
        }
      }
    }).observe({ type: 'paint', buffered: true });
  } else {
    mark('js.paint.unsupported');
  }
})
