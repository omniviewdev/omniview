import type { OfferInput, OfferResult } from '@omniviewdev/runtime/ui/extensions/v2';

import type plugin from './extension.js';

type Offers = typeof plugin.offers;

export function describe(input: OfferInput<Offers['describe']>): OfferResult<Offers['describe']> {
  return { text: `${input.kind} ${input.name}` };
}
