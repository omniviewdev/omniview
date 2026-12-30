import { useEffect, useState } from 'react';
import type { Block, MarkdownDocument } from '../engine/document';

/** Draws a block again when it could not be parsed in this step. */
export function useReady(document: MarkdownDocument, block: Block) {
  const [, again] = useState(0);
  useEffect(() =>
    document.whenReady(block, () => {
      again((times) => times + 1);
    }),
  );
}
