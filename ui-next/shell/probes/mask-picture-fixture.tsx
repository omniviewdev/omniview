// A monochrome picture from the window's visual store, drawn by the kit, for the probe (mask-picture-probe.mjs): the store and the kit's parts are the product's own; only what the host would answer is invented. A second HTML
// entry that the probe builds on its own; `vite build` of the channel never reaches it.
//
// The store knows one type, whose visual is a mask. "Draw a tile" mounts one more `ResourceGlyph` of it, and "Draw a graph node" the same picture as the graph draws it.
import '@omniviewdev/kit/styles.css';
import '../../global.css';
import {
  GraphDefs,
  GraphNodeShape,
  ResourceGlyph,
  ThemeProvider,
  VisualSourceProvider,
  type GraphNodeShapeProps,
} from '@omniviewdev/kit';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { VisualStore } from '../../../packages/omniviewdev-runtime/src/visuals/store';

const SRC = '/_visuals/mask.png';
const TYPE = 'type:probe';

const store = new VisualStore({
  types: async () =>
    Promise.resolve({
      epoch: 'probe',
      types: { [TYPE]: { id: 1, src: SRC, mode: 'mask' as const } },
    }),
  watch: async () => Promise.resolve({ bindings: [] }),
  unwatch: async () => Promise.resolve(),
  listen: () => () => undefined,
  onReconnect: () => () => undefined,
});
// The first reader starts the store, as the window's first glyph does; the store then knows the picture before anything draws it.
store.subscribe(TYPE, () => undefined);

const NODE: GraphNodeShapeProps['node'] = {
  id: 'node',
  x: 12,
  y: 12,
  radius: 12,
  centre: false,
  label: '',
  sublabel: undefined,
  labelSide: 'below',
  labelled: false,
  hue: 'blue',
  state: 'present',
  mark: undefined,
  dimmed: false,
  hiddenConnections: 0,
  icon: { glyph: 'box', src: SRC, mode: 'mask', tone: 'blue' },
};

function Fixture() {
  const [tiles, setTiles] = useState(0);
  const [graph, setGraph] = useState(false);
  return (
    <VisualSourceProvider source={store}>
      <button
        type="button"
        onClick={() => {
          setTiles((count) => count + 1);
        }}
      >
        Draw a tile
      </button>
      <button
        type="button"
        onClick={() => {
          setGraph(true);
        }}
      >
        Draw a graph node
      </button>
      {Array.from({ length: tiles }, (_, index) => (
        <ResourceGlyph
          key={index}
          type={TYPE}
          fallback="box"
          tone="blue"
          data-tile={String(index)}
        />
      ))}
      {graph ? (
        <svg width={24} height={24}>
          <GraphDefs hatchId="hatch" masks={[[SRC, 'mask']]} />
          <GraphNodeShape node={NODE} hatchId="hatch" maskId="mask" showLabel={false} />
        </svg>
      ) : null}
    </VisualSourceProvider>
  );
}

createRoot(document.getElementById('root')!).render(
  <ThemeProvider themeId="void">
    <Fixture />
  </ThemeProvider>,
);
