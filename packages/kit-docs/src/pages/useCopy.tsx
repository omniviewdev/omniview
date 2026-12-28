import { useCallback, useEffect, useState, type ReactNode } from 'react';
import { Icon } from '@omniviewdev/kit';

/**
 * Put a text on the clipboard and say so: `copy(text)` does it, and `toast` is what to draw somewhere on the page. The words are also a
 * live region, so that a reader who cannot see the toast hears it.
 */
export function useCopy(): { copy: (text: string) => void; toast: ReactNode } {
  const [state, setState] = useState<{ text: string; ok: boolean }>();

  useEffect(() => {
    if (!state) return;
    const timer = window.setTimeout(() => setState(undefined), 2000);
    return () => window.clearTimeout(timer);
  }, [state]);

  const copy = useCallback((text: string) => {
    navigator.clipboard.writeText(text).then(
      () => setState({ text, ok: true }),
      () => setState({ text, ok: false }),
    );
  }, []);

  const toast = (
    <div className="copy-toast" role="status" data-open={state ? '' : undefined}>
      {state && (
        <>
          <Icon name={state.ok ? 'check' : 'octagon-x'} size={12} />{' '}
          <span>
            {state.ok ? 'Copied' : 'The clipboard is unavailable'}{' '}
            <code>{state.ok ? state.text : ''}</code>
          </span>
        </>
      )}
    </div>
  );
  return { copy, toast };
}
