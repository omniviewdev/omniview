import { Call } from '@wailsio/runtime';
import type { Representation, Value } from './domain';
import type { ExtensionRootProof } from './extensionRoot';
import { encodeRequestJSON } from './requestJSON';

const binding = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper.ReviewResourceChange';

export type ResourceReviewDraft = {
  readonly root: ExtensionRootProof;
  readonly expectedRevision: string;
  readonly representation: Representation;
  readonly input: Value;
};

export function encodeResourceReview(reviewId: string, draft: ResourceReviewDraft): string {
  return encodeRequestJSON({ prepare: { reviewId, ...draft } });
}

/** Host-only transport. Native code owns the diff, approval, and commit. */
export const resourceReviewTransport = {
  async reserve(reviewId: string): Promise<void> {
    await Call.ByName(binding, JSON.stringify({ reserve: reviewId }));
  },
  async prepare(encoded: string): Promise<void> {
    await Call.ByName(binding, encoded);
  },
  async discard(reviewId: string): Promise<void> {
    await Call.ByName(binding, JSON.stringify({ discard: reviewId }));
  },
};
