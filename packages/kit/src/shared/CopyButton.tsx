import { useState } from 'react';
import { IconButton } from '../components/IconButton';
import type { IconName } from '../components/Icon';
import hidden from './visuallyHidden.module.css';

type Copying = { readonly of: string; readonly state: 'copying' | 'copied' | 'failed' };

/** A glyph that copies a text and says so: a check, and words for a screen reader. A copy that the page may not make is said in the open. */
export function CopyButton({
  text,
  label,
  copied,
  failed,
  icon = 'copy',
  tip,
}: {
  readonly text: string;
  readonly label: string;
  readonly copied: string;
  readonly failed: string;
  readonly icon?: IconName | undefined;
  readonly tip?: string | undefined;
}) {
  const [last, setLast] = useState<Copying>();
  // What was said about a copy is not true of another text.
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
        {state === 'copied' ? copied : state === 'failed' ? failed : null}
      </span>
      <IconButton
        icon={state === 'copied' ? 'check' : icon}
        label={label}
        variant="ghost"
        size="row"
        busy={state === 'copying'}
        data-ov-tip={tip}
        onClick={copy}
      />
    </>
  );
}
