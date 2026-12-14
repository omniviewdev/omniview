import { useLayoutEffect, useRef, useState, type CSSProperties } from 'react';
import type { TokenName } from '@omniviewdev/kit';
import type { Appearance } from './appearance';

export type TokenValues = Partial<Record<TokenName, string>>;

type Selection = { part: string; group: string; name: string };
type Props = Selection & {
  appearance: Appearance;
  overrides: TokenValues;
  tokenNames: readonly TokenName[];
  onReadTokens: (values: TokenValues) => void;
};

export type PreviewUpdate = Omit<Props, 'part' | 'onReadTokens'> & {
  type: 'kit-preview:update';
  revision: number;
};

export type PreviewReading = {
  type: 'kit-preview:reading';
  revision: number;
  values: TokenValues;
};

export type PreviewSize = {
  type: 'kit-preview:size';
  height: number;
};

/** A key the example did not use and the page may: `⌘K` and `/` open search. */
export type PreviewKey = {
  type: 'kit-preview:key';
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
};

export function Preview({ part, group, name, appearance, overrides, tokenNames, onReadTokens }: Props) {
  const frame = useRef<HTMLIFrameElement>(null);
  const revision = useRef(0);
  const [loadCount, setLoadCount] = useState(0);
  const [height, setHeight] = useState<number>();
  const { theme, density, textSize } = appearance;

  useLayoutEffect(() => {
    function read(event: MessageEvent<PreviewReading>) {
      if (
        event.origin === window.location.origin &&
        event.source === frame.current?.contentWindow &&
        event.data?.type === 'kit-preview:reading' &&
        event.data.revision === revision.current
      ) onReadTokens(event.data.values);
    }
    window.addEventListener('message', read);
    return () => window.removeEventListener('message', read);
  }, [onReadTokens]);

  useLayoutEffect(() => {
    function resize(event: MessageEvent<PreviewSize>) {
      if (
        event.origin === window.location.origin &&
        event.source === frame.current?.contentWindow &&
        event.data?.type === 'kit-preview:size'
      ) setHeight(event.data.height);
    }
    window.addEventListener('message', resize);
    return () => window.removeEventListener('message', resize);
  }, []);

  useLayoutEffect(() => {
    function forward(event: MessageEvent<PreviewKey>) {
      if (
        event.origin === window.location.origin &&
        event.source === frame.current?.contentWindow &&
        event.data?.type === 'kit-preview:key'
      ) {
        const { key, metaKey, ctrlKey } = event.data;
        window.dispatchEvent(new KeyboardEvent('keydown', { key, metaKey, ctrlKey, bubbles: true, cancelable: true }));
      }
    }
    window.addEventListener('message', forward);
    return () => window.removeEventListener('message', forward);
  }, []);

  useLayoutEffect(() => {
    if (loadCount === 0) return;
    const update: PreviewUpdate = {
      type: 'kit-preview:update',
      revision: ++revision.current,
      group,
      name,
      appearance: { theme, density, textSize },
      overrides,
      tokenNames,
    };
    frame.current?.contentWindow?.postMessage(update, window.location.origin);
  }, [loadCount, group, name, theme, density, textSize, overrides, tokenNames]);

  return (
    <iframe
      ref={frame}
      className="preview-frame"
      style={height === undefined ? undefined : { '--content-height': `${height}px` } as CSSProperties}
      title={`${part}: ${name} live preview`}
      src={`${import.meta.env.BASE_URL}frame.html`}
      onLoad={() => setLoadCount((count) => count + 1)}
    />
  );
}
