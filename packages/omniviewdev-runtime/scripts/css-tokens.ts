/** The items of `host/css-tokens@1`: the custom properties the kit declares, and the layer a plugin's CSS goes in. */
import assert from 'node:assert/strict';
import postcss from 'postcss';
import type { SurfaceItems } from './surface.ts';

const pluginLayer = 'ov.plugin';

/**
 * `token:<name>` for every `--ov-` custom property that `tokens` declares, once however many themes declare it, and
 * `layer:ov.plugin`, which `layers` must place in its layer order. An `--ov-plugin-` name is a plugin's own.
 */
export function cssItems(tokens: string, layers: string): SurfaceItems {
  const keys = new Set<string>();
  postcss.parse(tokens).walkDecls(/^--ov-/, ({ prop }) => {
    if (!prop.startsWith('--ov-plugin-')) {
      keys.add(`token:${prop}`);
    }
  });
  assert.ok(keys.size > 0, 'The kit stylesheet declares no --ov- token');

  const ordered = postcss
    .parse(layers)
    .nodes.some(
      (node) =>
        node.type === 'atrule' &&
        node.name === 'layer' &&
        node.nodes === undefined &&
        postcss.list.comma(node.params).includes(pluginLayer),
    );
  assert.ok(ordered, `The kit's layer order has no ${pluginLayer}, which plugin CSS is wrapped in`);
  keys.add(`layer:${pluginLayer}`);
  return { keys, required: new Set() };
}
