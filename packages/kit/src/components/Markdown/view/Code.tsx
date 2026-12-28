import { memo, startTransition, useEffect, useState, type ReactNode } from 'react';
import { Button } from '../../Button';
import type * as Highlighter from '../highlight/scan';
import styles from '../Markdown.module.css';
import type { MarkdownCode } from '../types';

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
  return scan === undefined
    ? text
    : scan.read(text).map((run) => <RunView key={run.start} run={run} />);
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
    text
  );
}

function CopyCode({ text }: { readonly text: string }) {
  const [state, setState] = useState<'idle' | 'copying' | 'copied' | 'failed'>('idle');
  const copy = async () => {
    if (state === 'copying') {
      return;
    }

    setState('copying');
    try {
      await navigator.clipboard.writeText(text);
      setState('copied');
    } catch {
      setState('failed');
    }
  };

  return (
    <div className={styles.codeBar}>
      <Button variant="ghost" size="compact" icon="copy" busy={state === 'copying'} onClick={copy}>
        Copy code
      </Button>
      <span role="status">
        {state === 'copied'
          ? 'Code copied'
          : state === 'failed'
            ? 'Could not copy code. Select the code to copy it manually.'
            : null}
      </span>
    </div>
  );
}

export function CodeBlock({ code: { language, text, complete } }: { readonly code: MarkdownCode }) {
  return (
    <div className={styles.codeBlock}>
      {/* What was said about a copy is not true of other code. Code that is still being written keeps its button. */}
      <CopyCode key={complete ? text : ''} text={text} />
      <pre tabIndex={0} role="group" aria-label="Code" data-ov-scroll-region="">
        <code>
          <Highlighted language={language} text={text} />
        </code>
      </pre>
    </div>
  );
}
