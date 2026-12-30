// Pass this function to Playwright locator.evaluate on a settled, fixed-height kit DataTable.
// Keep it self-contained so the same function works in an owned WKWebView evaluation.
export async function scrollTable(region, speed = 'fast') {
  const steps = {
    read: [7, 14, 28, 56, 42, 21, 7],
    mid: [28, 56, 84, 112, 84, 56, 28],
    fast: [84, 280, 420, 560, 420, 280, 84],
    paired: [84, 280, 840, 1120, 420, 280, 84],
  }[speed];
  if (!Array.isArray(steps)) throw new Error('Expected read, mid, fast or paired');
  const table = region.querySelector(':scope > table[aria-rowcount]');
  const body = table?.tBodies[0];
  const count = Number(table?.getAttribute('aria-rowcount')) - 1;
  const limit = region.scrollHeight - region.clientHeight;
  if (
    !body ||
    table.hasAttribute('data-ov-loading') ||
    !(count > 0) ||
    region.clientHeight <= 0 ||
    limit < Math.max(...steps)
  ) {
    throw new Error('Need a visible, settled DataTable with at least one full stride of travel');
  }
  const frame = () => new Promise((resolve) => requestAnimationFrame(resolve));
  const start = region.scrollTop;
  const intervals = [];
  let early = 0,
    late = 0,
    peak = 0,
    distance = 0;
  try {
    region.scrollTop = 0;
    await frame();
    await frame();
    const height = body.querySelector('tr[data-ov-index]')?.getBoundingClientRect().height;
    const viewport = region.clientHeight - table.tHead.getBoundingClientRect().height;
    if (!(height > 0 && viewport > 0) || Math.abs(count * height - viewport - limit) > 1) {
      throw new Error('Expected a fixed-height, ungrouped table with no extra scroll content');
    }
    function covered(top) {
      const rows = body.querySelectorAll(':scope > tr[data-ov-index]');
      peak = Math.max(peak, rows.length);
      const first = Number(rows[0]?.dataset.ovIndex);
      if (
        !(first >= 0) ||
        first * height > top ||
        (first + rows.length) * height < top + viewport - 0.5
      )
        return false;
      for (let i = 0; i < rows.length; i++) {
        if (Number(rows[i].dataset.ovIndex) !== first + i) return false;
      }
      return true;
    }
    if (!covered(0)) throw new Error('Initial window incomplete');
    let previous = await frame();
    let direction = 1;
    for (let i = 0; i < 252; i++) {
      const from = region.scrollTop;
      if (i % 42 === 21) direction *= -1;
      const step = steps[i % steps.length];
      if (from + direction * step < 0 || from + direction * step > limit) direction *= -1;
      region.scrollTop = Math.max(0, Math.min(limit, from + direction * step));
      const top = region.scrollTop;
      distance += Math.abs(top - from);
      if (!covered(top)) early++;
      const now = await frame();
      intervals.push(now - previous);
      previous = now;
      if (
        !region.isConnected ||
        region.scrollTop !== top ||
        region.scrollHeight - region.clientHeight !== limit ||
        Number(table.getAttribute('aria-rowcount')) !== count + 1
      )
        throw new Error('Table changed during replay');
      if (!covered(top)) late++;
    }
    if (!distance) throw new Error('Scroll did not move');
    intervals.sort((a, b) => a - b);
    const q = (p) => intervals[Math.ceil(intervals.length * p) - 1];
    return {
      speed,
      count,
      height,
      viewport,
      distance,
      samples: intervals.length,
      early,
      late,
      peak,
      p50: q(0.5),
      p95: q(0.95),
      p99: q(0.99),
      over25: intervals.filter((ms) => ms > 25).length,
    };
  } finally {
    region.scrollTop = start;
  }
}
