import { memo, startTransition, useEffect, useState, type ReactNode } from 'react';
import { CopyButton } from '../../../shared/CopyButton';
import type * as Highlighter from '../highlight/scan';
import { MOST_IN_BLOCK, MOST_ON_LINE } from '../engine/limits';
import { isEndless } from '../engine/text';
import styles from '../Markdown.module.css';
import type { MarkdownCode } from '../types';
import { Endless } from './words';

/** What is longer is the name of no language, and no use as a label. */
const LONGEST_LANGUAGE = 40;

/** Past this, the elements of the colours cost more than they tell. */
const MOST_COLOURED = 64 * 1024;

let loading: Promise<typeof Highlighter> | undefined;
let loaded: typeof Highlighter | undefined;

async function load(): Promise<typeof Highlighter> {
  loading ??= import('../highlight/scan').then(
    (highlighter) => {
      loaded = highlighter;
      return highlighter;
    },
    (error: unknown) => {
      // The next block that is drawn asks again.
      loading = undefined;
      throw error;
    },
  );
  return loading;
}

const RunView = memo(function RunView({ run }: { readonly run: Highlighter.Run }) {
  return run.tokens.map(({ role, text }, at) =>
    role === undefined ? (
      text
    ) : (
      <span key={at} data-ov-syntax={role}>
        {text}
      </span>
    ),
  );
});

export const Written = ({ text }: { readonly text: string }) => (
  <pre className={styles.plain}>{text}</pre>
);

function Coloured({
  highlighter,
  language,
  text,
}: {
  readonly highlighter: typeof Highlighter;
  readonly language: string;
  readonly text: string;
}): ReactNode {
  const [scan] = useState(() => highlighter.scanOf(language));
  const runs = scan?.read(text) ?? [];
  const pieces = runs.reduce((sum, { tokens }) => sum + tokens.length, 0);
  const most = Math.min(2 * MOST_IN_BLOCK, MOST_ON_LINE * text.split('\n').length);
  // Counted, whatever the highlighter was to stop at.
  return runs.length === 0 || pieces > most || isEndless(text) ? (
    <Endless text={text} />
  ) : (
    runs.map((run) => <RunView key={run.start} run={run} />)
  );
}

/** Code in the colours of its language. The first time it is plain, and coloured once the rules are here. */
function Highlighted({ language, text }: { readonly language: string; readonly text: string }) {
  const [highlighter, setHighlighter] = useState(() => loaded);
  const wanted = language !== '' && text.length <= MOST_COLOURED;
  useEffect(() => {
    if (!wanted || highlighter !== undefined) {
      return undefined;
    }

    let gone = false;
    void load().then(
      (module) => {
        if (!gone) {
          startTransition(() => {
            setHighlighter(module);
          });
        }
      },
      () => {
        // Without its colours the code is as readable as it was.
      },
    );
    return () => {
      gone = true;
    };
  }, [wanted, highlighter]);
  return wanted && highlighter !== undefined ? (
    <Coloured key={language} highlighter={highlighter} language={language} text={text} />
  ) : (
    <Endless text={text} />
  );
}

export function CodeBlock({ code: { language, text } }: { readonly code: MarkdownCode }) {
  return (
    <div className={styles.codeBlock}>
      <pre tabIndex={0} role="group" aria-label="Code" data-ov-scroll-region="">
        <code>
          <Highlighted language={language} text={text} />
        </code>
      </pre>
      <div className={styles.codeBar} data-ov-selectable="none">
        {/* Painted by the stylesheet, so that it is no part of a text that is selected and copied. */}
        {language === '' || language.length > LONGEST_LANGUAGE ? null : (
          <span className={styles.language} data-ov-language={language} />
        )}
        <CopyButton
          text={text}
          label="Copy code"
          copied="Code copied"
          failed="Could not copy code. Select the code to copy it manually."
        />
      </div>
    </div>
  );
}
