import { OFFER_ORDER } from '@omniviewdev/runtime/internal/extensions-v2';
import { useHostBarItem } from './plugins/host/placements/hostItems';
import { useRegistryThemePreview } from './registryThemePreview';

/**
 * The registry theme being previewed, as one item of the status bar for as long as the preview is on: the way to end it from wherever the person is, and the last of the bar's items as the host's own are. It is the host's own item and not an offer, so no switch
 * or cap of extensions can take it from the bar while the window wears a theme that was never saved. It renders nothing: the bar draws it as it draws every item.
 */
export function RegistryThemePreviewItem() {
  const session = useRegistryThemePreview();
  useHostBarItem(
    session?.current === undefined
      ? undefined
      : {
          id: 'host/theme-preview',
          point: 'status-bar',
          label: 'Theme preview',
          order: OFFER_ORDER.max,
          face: { icon: 'paintbrush', text: 'End theme preview', tip: 'Restore your saved theme' },
          press: { kind: 'press', run: session.close },
        },
  );
  return null;
}
