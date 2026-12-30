import { useEffect, useState } from 'react';
import { IconButton } from '@omniviewdev/kit';

/** A button that puts a text on the clipboard: a glyph, and the glyph says it was done. `text` may be a promise's, for one that is fetched when it is asked for. */
export function CopyButton({
  text,
  label,
}: {
  text: string | (() => Promise<string>);
  label: string;
}) {
  const [status, setStatus] = useState<'copied' | 'failed'>();

  useEffect(() => {
    if (!status) return;
    const timer = window.setTimeout(() => setStatus(undefined), 1800);
    return () => window.clearTimeout(timer);
  }, [status]);

  return (
    <>
      <IconButton
        icon={status === 'copied' ? 'check' : status === 'failed' ? 'octagon-x' : 'copy'}
        label={label}
        variant="ghost"
        size="row"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(typeof text === 'string' ? text : await text());
            setStatus('copied');
          } catch {
            setStatus('failed');
          }
        }}
      />
      <span className="sr-only" role="status">
        {status === 'copied' ? 'Copied' : status === 'failed' ? 'The clipboard is unavailable' : ''}
      </span>
    </>
  );
}
