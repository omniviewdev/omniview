import { TopRowButton } from '../TopRowButton';
import { useSettings } from './context';

/**
 * The top row's Settings control (ch16 S6, the Window actions: Settings `⌘,`; the mock's `#topbar-settings`): a top-row button named Settings that opens the sheet (`TopRowButton` says the rest). The glyph is the mock's gear, the kit's `settings` (`LuSettings`).
 */
export function Gear() {
  const control = useSettings();
  return (
    <TopRowButton
      part="settings"
      label="Settings"
      icon="settings"
      command="host.settings.open"
      opens={control.mode === 'sheet' ? 'dialog' : undefined}
      onPress={control.open}
    />
  );
}
