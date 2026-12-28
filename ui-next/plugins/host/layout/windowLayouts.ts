import { createColumnLayouts, type ColumnLayouts } from '../../../page/columnLayout';
import { browserLifecycle } from '../../../shell/session';
import {
  createHostDocument,
  runtimeHostDocumentClient,
  type HostDocumentClient,
} from '../../../shell/settings/hostDocument';
import { LAYOUT_DOCUMENT } from '../../../shell/settings/layoutReset';

// Where the window keeps the arrangements a person chose: the host's settings category `layout`, one text setting `document` (`internal/settings/layout.go`), read and written through the host's settings service and followed through its
// `settings/changed`, so a choice made in one window is the other's with no reload. The store is the page's (`page/columnLayout`); this is the host's side of it: the document's client as the store's backend.

/**
 * The window's layout store: ONE for the window, over the host's document. The window starts it (`activate`) when it starts, before any page is drawn, and disposes it when it goes. `client` is the host's settings service as a document reads it;
 * the runtime's is the default.
 */
export function createWindowLayouts(
  client: HostDocumentClient = runtimeHostDocumentClient(),
): ColumnLayouts {
  return createColumnLayouts({
    backend: createHostDocument(client, LAYOUT_DOCUMENT),
    lifecycle: browserLifecycle(),
  });
}
