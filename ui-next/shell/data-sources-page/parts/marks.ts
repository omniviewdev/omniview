import grafana from './marks/grafana.svg?no-inline';
import prometheus from './marks/prometheus.svg?no-inline';

// The brand marks that only this page draws, so they are files the window fetches when a mark is drawn and not part of the kit, which every start of the window pays for.
// Each is the Simple Icons drawing in the brand's colour, pinned by a hash in the test, with its source and guideline in docs/ui-next/brand-marks/simple-icons.md.
// Keyed by the name a plugin writes for its icon. A Map: the name is a plugin's, and `constructor` is a name.
const IMAGES: ReadonlyMap<string, string> = new Map([
  ['SiGrafana', grafana],
  ['SiPrometheus', prometheus],
]);

/** The address of the mark the page holds for an icon's name, on the window's own origin; `undefined` for a name it holds none for. */
export const sourceMarkImage = (name: string): string | undefined => IMAGES.get(name);
