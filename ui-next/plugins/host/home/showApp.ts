import { addListener } from '../../../listen';

/** Told which plugin's connections are to be shown. */
type Show = (plugin: string) => void;
const homes = new Set<Show>();

/** A Home that is drawn is asked to show the connections of a plugin until the function it answers is called. */
export const onShowApp = (show: Show): (() => void) => addListener(homes, show);

/** Takes the person to the first connection of a plugin, on the Home that is on screen. */
export function showApp(plugin: string): void {
  for (const show of [...homes]) {
    show(plugin);
  }
}
