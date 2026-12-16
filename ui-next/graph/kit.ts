import { diffRecords, justBefore, parseInstant } from '@omniviewdev/kit';
import type { GraphKit } from '@omniviewdev/runtime/api';

/** The kit's functions that the runtime's graph helpers call. The runtime imports none of the kit at run time (the kit carries a stylesheet, and the runtime's `api` is loaded by the stable build), so the page hands them over, as it hands over its words (`words.ts`). */
export const GRAPH_KIT: GraphKit = { parseInstant, justBefore, diffRecords };
