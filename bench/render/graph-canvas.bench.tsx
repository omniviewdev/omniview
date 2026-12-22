/// <reference types="vite/client" />

import { useState } from 'react';
import { flushSync } from 'react-dom';
import { describe } from 'vitest';
import { GraphCanvas, ThemeProvider } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';

import { FLOW_KINDS, SAMPLE_NOUNS, graphScenarios, type FlowGraph } from '../../packages/kit/src/components/GraphCanvas/exampleGraphs';
import { screenBench } from './harness/bench';
import { forceLayout, mount, nextFrame, waitFor, type Mounted } from './harness/dom';

// Keep all 250 cards on screen, including leaves that would otherwise dock. Build the
// observations before timing; untouched records keep their identity across deliveries.
const cluster = graphScenarios.cluster250();
const initial: FlowGraph = { ...cluster, nodes: cluster.nodes.map((node) => ({ ...node, form: 'card' })) };
const healthy = initial.nodes.filter((node) => node.activity === 'healthy').slice(0, 50).map((node) => node.id);
const replacements = new Map(healthy.slice(0, 10).map((id) => [id, `${id}-next`]));
if (initial.nodes.length !== 250 || initial.edges.length !== 500) {
  throw new Error('Expected a 250-node, 500-edge cluster');
}

// A rollout removes ten instances and adds ten new ones, including their incident links.
const rollout: FlowGraph = {
  ...initial,
  nodes: initial.nodes.map((node) => {
    const id = replacements.get(node.id);
    return id === undefined ? node : { ...node, id, label: id, sublabel: 'Starting', activity: 'progress' };
  }),
  edges: initial.edges.map((edge) => {
    const from = replacements.get(edge.from) ?? edge.from;
    const to = replacements.get(edge.to) ?? edge.to;
    return from === edge.from && to === edge.to ? edge : { ...edge, id: `${edge.id}-next`, from, to };
  }),
};

function GraphScreen({ graph }: { readonly graph: FlowGraph }) {
  const [selectedId, select] = useState<string>();
  return (
    <ThemeProvider>
      <GraphCanvas {...graph} state="ready" layout="flow" label="Live cluster graph" kinds={FLOW_KINDS} nouns={SAMPLE_NOUNS} selectedId={selectedId} onSelect={select} />
    </ThemeProvider>
  );
}

const first = <GraphScreen graph={initial} />;
const card = '[data-ov-form="card"][data-ov-id]';

async function firstPaint({ container }: Mounted) {
  await waitFor(() => container.querySelector('svg g[data-ov-id] > path[d]'), { label: 'routed graph lines' });
  // A flow's cards mount in slices over later tasks: the drawing is all there when the last one is.
  await waitFor(() => container.querySelectorAll(card).length === 250, { label: '250 mounted flow cards' });
  // A frame callback runs before paint. Leave a full paint opportunity before teardown.
  await nextFrame();
  await nextFrame();
  const cards = container.querySelectorAll(card);
  if (cards.length !== 250 || !cards.item(0).getBoundingClientRect().width) {
    throw new Error(`Expected 250 laid-out flow cards, found ${cards.length}`);
  }
}

function updateBench(name: string, graph: FlowGraph, pending: ReadonlySet<string>) {
  const next = <GraphScreen graph={graph} />;
  let mounted: Mounted;
  let changed = false;
  const inProgress = () => mounted.container.querySelectorAll<HTMLElement>(`${card}[data-ov-activity="progress"]`);
  const update = async () => {
    changed = !changed;
    flushSync(() => mounted.root.render(changed ? next : first));
    // The layout runs in a worker: the new cards are drawn when its answer is.
    await waitFor(() => inProgress().length === (changed ? pending.size : 0), { label: 'the changed cards' });
    // Measure commit and browser layout without a refresh-interval floor on small updates.
    forceLayout();
  };
  const checkProgress = () => {
    for (const node of inProgress()) {
      if (!pending.has(node.dataset.ovId ?? '')) throw new Error(`Unexpected in-progress card: ${node.dataset.ovId}`);
    }
  };
  screenBench(name, update, {
    setup: async () => {
      changed = false;
      mounted = mount(first);
      await firstPaint(mounted);
      // Verify both directions outside the timed samples, ending on the original observation.
      await update();
      checkProgress();
      await update();
    },
    teardown: () => mounted.unmount(),
  });
}

// A live status word and role on 50 cards is paint too: the same 250 cards stay where they are and no line is routed again.
const observed = new Set(healthy.slice(0, 50));
if (observed.size !== 50) throw new Error('Expected 50 distinct healthy instances');
const statusFacts: FlowGraph = {
  ...initial,
  nodes: initial.nodes.map((node) => observed.has(node.id) ? { ...node, status: { role: 'attention', label: 'Degraded' } } : node),
};

function statusBench(name: string, graph: FlowGraph) {
  const next = <GraphScreen graph={graph} />;
  let mounted: Mounted;
  let changed = false;
  const update = () => {
    changed = !changed;
    flushSync(() => mounted.root.render(changed ? next : first));
    forceLayout();
  };
  const checkStatus = (expectedCount: number) => waitFor(
    () => mounted.container.querySelectorAll(`${card}[data-ov-status="attention"]`).length === expectedCount,
    { label: `${String(expectedCount)} cards with a status` },
  );
  screenBench(name, update, {
    setup: async () => {
      changed = false;
      mounted = mount(first);
      await firstPaint(mounted);
      // Verify both directions outside the timed samples, ending on the original observation.
      update();
      await checkStatus(observed.size);
      update();
      await checkStatus(0);
    },
    teardown: () => mounted.unmount(),
  });
}

describe('graph canvas, 250 flow cards / 500 links', () => {
  screenBench('first paint (fresh mount through paint and teardown)', async () => {
    const mounted = mount(first);
    try {
      await firstPaint(mounted);
    } finally {
      mounted.unmount();
    }
  });
  updateBench('20-change delta through layout (10 removed, 10 added)', rollout, new Set(replacements.values()));

  // Healthy and in-progress have the same folding eligibility. Change only the paint field.
  for (const count of [20, 50]) {
    const checking = new Set(healthy.slice(0, count));
    if (checking.size !== count) throw new Error(`Expected ${count} distinct healthy instances`);
    const statusOnly: FlowGraph = {
      ...initial,
      nodes: initial.nodes.map((node) => checking.has(node.id) ? { ...node, activity: 'progress' } : node),
    };
    updateBench(`status-only batch through layout (${count} activity changes)`, statusOnly, checking);
  }

  statusBench('live status batch through paint (50 status words and roles)', statusFacts);
});
