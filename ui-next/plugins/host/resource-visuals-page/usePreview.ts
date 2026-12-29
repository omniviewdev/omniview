import { useEffect, useState } from 'react';
import {
  visualProblem,
  type VisualEngineClient,
  type VisualPreview,
  type VisualPreviewDraft,
} from './rules';

/** How long the question must stay the same before the engine is asked: a key held down in the list, or typing in the form, asks once. */
const WAIT = 150;

/** What the engine says of `draft`, a moment after it stops changing, or its words where it could not say. The answer of another question is never shown, but for the one before it while the same entry is asked about again. `at` changes when the answer may be another one. */
export function usePreview(
  engine: VisualEngineClient,
  entry: string,
  draft: VisualPreviewDraft | undefined,
  at: unknown,
): VisualPreview | string | undefined {
  const [held, setHeld] = useState<{ entry: string; answer: VisualPreview | string }>();
  // The question's text stands for it: a new object for the same question asks nothing again.
  const text = draft === undefined ? undefined : JSON.stringify(draft);
  useEffect(() => {
    if (text === undefined) {
      return undefined;
    }

    let live = true;
    const tell = (answer: VisualPreview | string): void => {
      if (live) {
        setHeld({ entry, answer });
      }
    };
    const timer = setTimeout(() => {
      engine.preview(JSON.parse(text) as VisualPreviewDraft).then(tell, (error: unknown) => {
        tell(visualProblem(error, 'The matches are unavailable.'));
      });
    }, WAIT);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [engine, entry, text, at]);
  return text !== undefined && held?.entry === entry ? held.answer : undefined;
}
