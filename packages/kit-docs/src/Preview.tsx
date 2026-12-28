import { useLayoutEffect, useRef, useState } from 'react';
import type { TokenName } from '@omniviewdev/kit';
import type { PreviewLayout } from '../scripts/exampleSources';
import type { Appearance } from './appearance';
import { siteURL } from './site';

export type TokenValues = Partial<Record<TokenName, string>>;

type Props = {
  /** The part the example belongs to: its group, in the registry the frame draws from. */
  part: string;
  name: string;
  layout: PreviewLayout;
  appearance: Appearance;
  overrides: TokenValues;
  /** The tokens the page wants the values of, in this frame's theme; none for a frame it does not read. */
  tokenNames?: readonly TokenName[] | undefined;
  onReadTokens?: ((values: TokenValues) => void) | undefined;
  /** How tall the frame is, in pixels: the page decides, from `onContentHeight` or from what the person dragged. */
  height: number;
  /** How tall the example is, as the frame measures it. A frame that fills does not report: its height is the page's. */
  onContentHeight?: ((height: number) => void) | undefined;
};

export type PreviewUpdate = Pick<Props, 'name' | 'layout' | 'appearance' | 'overrides'> & {
  type: 'kit-preview:update';
  revision: number;
  group: string;
  tokenNames: readonly TokenName[];
};

export type PreviewReading = { type: 'kit-preview:reading'; revision: number; values: TokenValues };

export type PreviewSize = { type: 'kit-preview:size'; height: number };

/** A key the example did not use and the page may: `⌘K` and `/` open search. */
export type PreviewKey = {
  type: 'kit-preview:key';
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
};

type FromFrame = PreviewReading | PreviewSize | PreviewKey;

const NO_TOKENS: readonly TokenName[] = [];

export function Preview({
  part,
  name,
  layout,
  appearance,
  overrides,
  tokenNames = NO_TOKENS,
  onReadTokens,
  height,
  onContentHeight,
}: Props) {
  const frame = useRef<HTMLIFrameElement>(null);
  const revision = useRef(0);
  const [loadCount, setLoadCount] = useState(0);
  const { theme, density, textSize } = appearance;

  useLayoutEffect(() => {
    function receive(event: MessageEvent<FromFrame>) {
      if (event.origin !== window.location.origin || event.source !== frame.current?.contentWindow)
        return;
      const message = event.data;
      switch (message?.type) {
        case 'kit-preview:reading':
          if (message.revision === revision.current) onReadTokens?.(message.values);
          break;
        case 'kit-preview:size':
          onContentHeight?.(message.height);
          break;
        case 'kit-preview:key': {
          const { key, metaKey, ctrlKey } = message;
          window.dispatchEvent(
            new KeyboardEvent('keydown', {
              key,
              metaKey,
              ctrlKey,
              bubbles: true,
              cancelable: true,
            }),
          );
          break;
        }
      }
    }
    window.addEventListener('message', receive);
    return () => window.removeEventListener('message', receive);
  }, [onReadTokens, onContentHeight]);

  useLayoutEffect(() => {
    if (loadCount === 0) return;
    const update: PreviewUpdate = {
      type: 'kit-preview:update',
      revision: ++revision.current,
      group: part,
      name,
      layout,
      appearance: { theme, density, textSize },
      overrides,
      tokenNames,
    };
    frame.current?.contentWindow?.postMessage(update, window.location.origin);
  }, [loadCount, part, name, layout, theme, density, textSize, overrides, tokenNames]);

  return (
    <iframe
      ref={frame}
      className="preview-frame"
      style={{ height: `var(--preview-height, ${height}px)` }}
      title={`${part}: ${name} live preview`}
      src={siteURL('frame.html').href}
      onLoad={() => setLoadCount((count) => count + 1)}
    />
  );
}
