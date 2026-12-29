import { Fragment, memo, startTransition, useEffect, useState, type ReactNode } from 'react';
import hidden from '../../../shared/visuallyHidden.module.css';
import { IconButton } from '../../IconButton';
import type * as Highlighter from '../highlight/scan';
import { MOST_IN_BLOCK, MOST_ON_LINE } from '../engine/limits';
import { hasEndlessLine, isTangled, piecesOf } from '../engine/tangle';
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

/** Text that can be of any length. */
function Endless({ text }: { readonly text: string }): ReactNode {
  const pieces = piecesOf(text);
  return pieces.length === 1
    ? text
    : pieces.map((piece, at) => (
        <Fragment key={at}>
          <span className={styles.piece} data-ov-tangled={isTangled(piece.text) ? '' : undefined}>
            {piece.text}
          </span>
          {piece.endsLine ? '\n' : null}
        </Fragment>
      ));
}

export function Written({ text }: { readonly text: string }): ReactNode {
  // Words that are not broken can be wider than the page.
  return isTangled(text) ? (
    <pre
      tabIndex={0}
      role="group"
      aria-label="Text"
      className={styles.wide}
      data-ov-scroll-region=""
      data-ov-tangled=""
    >
      <Endless text={text} />
    </pre>
  ) : (
    <pre className={styles.plain}>
      <Endless text={text} />
    </pre>
  );
}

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
  return runs.length === 0 || pieces > most || hasEndlessLine(text) ? (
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

type Copying = { readonly of: string; readonly state: 'copying' | 'copied' | 'failed' };

function CopyCode({ text }: { readonly text: string }) {
  const [last, setLast] = useState<Copying>();
  // What was said about a copy is not true of other code.
  const state = last?.of === text ? last.state : undefined;
  const copy = async () => {
    if (last?.state === 'copying') {
      return;
    }

    setLast({ of: text, state: 'copying' });
    try {
      await navigator.clipboard.writeText(text);
      setLast({ of: text, state: 'copied' });
    } catch {
      setLast({ of: text, state: 'failed' });
    }
  };

  return (
    <>
      <span role="status" className={state === 'failed' ? undefined : hidden.root}>
        {state === 'copied'
          ? 'Code copied'
          : state === 'failed'
            ? 'Could not copy code. Select the code to copy it manually.'
            : null}
      </span>
      <IconButton
        icon={state === 'copied' ? 'check' : 'copy'}
        label="Copy code"
        variant="ghost"
        size="row"
        busy={state === 'copying'}
        onClick={copy}
      />
    </>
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
        {language === '' ? null : <span className={styles.language} data-ov-language={language} />}
        <CopyCode text={text} />
      </div>
    </div>
  );
}
