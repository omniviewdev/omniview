import { createContext } from 'react';
import type { ExtensionSettings } from './extensionSettings';

/** What the window holds of the switches of extensions (`extensionSettings.ts`): the Extensions page reads them and writes them through it. Host pages only. Absent: the window has no switches, and a page that offers them offers none. */
export const ExtensionSettingsContext = createContext<ExtensionSettings | null>(null);
