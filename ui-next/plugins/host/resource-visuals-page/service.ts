import * as ResourceVisuals from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/derived/resourcevisuals';
import type { VisualCatalog, VisualEngineClient, VisualPreview } from './rules';

/**
 * The visual engine's editing calls, for the host's own page only: the catalog of what it knows, the preview of a draft rule and the upload of an image. Plugin code runs in this realm and imports
 * `@omniviewdev/runtime` and its entries, so a binding exported from any of them is one every plugin can call: these are not exported from them, and are imported from here. This keeps the calls out of the
 * shared modules; it is not an access check.
 *
 * The answers are the engine's JSON as it is sent. A condition's value is a plain string, number or boolean on the wire (the engine's `Scalar` encodes itself so), which the generated models cannot say, so
 * the answers are read as the editor's own types, which describe that JSON.
 */
export const visualEngine: VisualEngineClient = {
  catalog: async () => (await ResourceVisuals.Catalog()) as unknown as VisualCatalog,
  preview: async (draft) =>
    (await ResourceVisuals.Preview(
      draft as unknown as Parameters<typeof ResourceVisuals.Preview>[0],
    )) as unknown as VisualPreview,
  putAsset: async (name, base64) => ResourceVisuals.PutAsset(name, base64),
  putPicture: async (name, base64) => ResourceVisuals.PutPicture(name, base64),
};
