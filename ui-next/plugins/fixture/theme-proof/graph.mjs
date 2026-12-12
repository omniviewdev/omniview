import { GraphCanvas } from '@omniviewdev/kit';
import { createElement, useState } from 'react';

const nodes = [
  { id: 'application', label: 'Application', kind: 'service', step: 0, state: 'present', live: true },
  { id: 'worker', label: 'Worker', kind: 'service', step: 1, state: 'present', live: true },
];
const edges = [{ id: 'work', from: 'application', to: 'worker', label: 'Uses', state: 'present' }];
const kinds = { service: { label: 'Service', hue: 'cyan', glyph: 'box' } };
const nouns = { node: { noun: 'service', plural: 'services' }, edge: { noun: 'connection', plural: 'connections' } };

// Draw the actual scene edge with the palette handed to this mounted engine.
// Do not read CSS in the fixture: EngineSurface owns that work on repaint.
const engine = {
  name: 'Theme proof canvas',
  mount({ element }) {
    const canvas = element.ownerDocument.createElement('canvas');
    element.append(canvas);
    const context = canvas.getContext('2d');
    return {
      render({ scene, size, viewport, palette }) {
        canvas.width = Math.ceil(size.width);
        canvas.height = Math.ceil(size.height);
        context.fillStyle = palette.background;
        context.fillRect(0, 0, canvas.width, canvas.height);
        context.translate(viewport.x, viewport.y);
        context.scale(viewport.k, viewport.k);
        context.strokeStyle = palette.edge;
        context.lineWidth = 4 / viewport.k;
        for (const edge of scene.edges) {
          context.beginPath();
          context.moveTo(edge.x1, edge.y1);
          if (edge.cx === undefined || edge.cy === undefined) context.lineTo(edge.x2, edge.y2);
          else context.quadraticCurveTo(edge.cx, edge.cy, edge.x2, edge.y2);
          context.stroke();
        }
        context.fillStyle = palette.text;
        for (const node of scene.nodes) {
          context.beginPath();
          context.arc(node.x, node.y, node.radius, 0, 2 * Math.PI);
          context.fill();
          context.fillText(node.label, node.x + node.radius + 4, node.y);
        }
      },
      destroy: () => canvas.remove(),
    };
  },
};

function Graph() {
  const [selectedId, onSelect] = useState();
  return createElement(GraphCanvas, {
    state: 'ready', label: 'Service graph', nodes, edges, kinds, nouns, centreId: 'application', engine, selectedId, onSelect,
  });
}

export const contributionV1 = {
  plugin: { name: 'Theme paint proof' },
  sidebar: { label: 'Theme proof navigation', title: 'Theme proof', nodes: [{ id: 'graph', label: 'Service graph', icon: 'network' }] },
  pages: { graph: { kind: 'custom', scope: 'plugin', layout: 'pane', title: 'Service graph', icon: 'network', Body: Graph } },
  home: 'graph',
};
