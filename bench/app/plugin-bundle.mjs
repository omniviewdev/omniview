import fs from 'node:fs';
import path from 'node:path';

import { parse } from 'yaml';

export function kubernetesSource(root) {
  const source = process.env.KUBERNETES_SOURCE;
  if (source !== undefined && !source.trim()) {
    throw new Error('KUBERNETES_SOURCE must name a Kubernetes checkout');
  }
  return path.resolve(root, source ?? '../omniview-plugin-kubernetes');
}

/** OV_K8S_PLUGIN_DIST names the assets directory, not dist or an entry file. */
export function pluginAssetDirectory(root, override = process.env.OV_K8S_PLUGIN_DIST) {
  if (override !== undefined && !override.trim()) {
    throw new Error('OV_K8S_PLUGIN_DIST must name a built Kubernetes UI assets directory');
  }
  return override === undefined
    ? path.join(kubernetesSource(root), 'ui/dist/assets')
    : path.resolve(root, override);
}

/** The source of the module the bench page imports for the plugin's metadata: what its plugin.yaml says. */
export function pluginMetadataModule(file) {
  return `export default ${JSON.stringify(parse(fs.readFileSync(file, 'utf8')))};`;
}

/** OV_K8S_PLUGIN_METADATA names plugin.yaml. Like the assets override, a relative path resolves from the host root. */
export function pluginMetadataFile(root, override = process.env.OV_K8S_PLUGIN_METADATA) {
  if (override !== undefined && !override.trim()) {
    throw new Error('OV_K8S_PLUGIN_METADATA must name the selected Kubernetes plugin.yaml');
  }
  return override === undefined
    ? path.join(kubernetesSource(root), 'plugin.yaml')
    : path.resolve(root, override);
}

export function requirePluginBundle(assets) {
  const entry = path.join(assets, 'entry.js');
  const stat = fs.statSync(entry, { throwIfNoEntry: false });
  if (!stat?.isFile() || stat.size === 0) {
    throw new Error(`Kubernetes UI bundle is missing a nonempty regular entry.js: ${entry}`);
  }
}
