import { useLayoutEffect, useRef } from 'react';
import { createRoot } from 'react-dom/client';
import { MenuHost, ThemeProvider, TooltipHost } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';
import { groups } from '../content/registry';
import type {
  PreviewKey,
  PreviewReading,
  PreviewSize,
  PreviewUpdate,
  TokenValues,
} from './Preview';
import { searchShortcut } from './search/shortcut';
import { Stage } from './Stage';

const parent = window.parent;
const origin = window.location.origin;

function ExampleCanvas({ update }: { update: PreviewUpdate }) {
  const { group, name, appearance, overrides, revision, tokenNames, layout } = update;
  const Example = groups[group]?.[name];
  const stage = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    // Tell the page how tall the example is, so its frame fits it. A frame that fills has the height the page gave it: its stage is that tall.
    const element = stage.current;
    if (!element || layout === 'fill') return;
    let last = -1;
    const observer = new ResizeObserver(() => {
      const height = Math.ceil(element.getBoundingClientRect().height);
      if (height === last) return;
      last = height;
      const size: PreviewSize = { type: 'kit-preview:size', height };
      parent.postMessage(size, origin);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [layout]);

  useLayoutEffect(() => {
    // Put overrides on the document root so portals inherit them too.
    const root = document.documentElement;
    const entries = Object.entries(overrides);
    for (const [token, value] of entries) {
      if (value !== undefined) root.style.setProperty(token, value);
    }

    // Only the frame that the page reads the tokens of is asked to.
    if (tokenNames.length > 0) {
      const styles = getComputedStyle(root);
      const values: TokenValues = {};
      for (const token of tokenNames) {
        values[token] = styles.getPropertyValue(token).trim();
      }
      const reading: PreviewReading = { type: 'kit-preview:reading', revision, values };
      parent.postMessage(reading, origin);
    }

    return () => {
      for (const [token] of entries) root.style.removeProperty(token);
    };
  }, [overrides, revision, tokenNames]);

  return (
    <ThemeProvider
      themeId={appearance.theme}
      density={appearance.density}
      textSize={appearance.textSize}
    >
      <Stage layout={layout} stageRef={stage}>
        <MenuHost>
          {Example ? <Example key={`${group}/${name}`} /> : <p>Example not found.</p>}
        </MenuHost>
      </Stage>
    </ThemeProvider>
  );
}

const root = createRoot(document.getElementById('root')!);

function render(update?: PreviewUpdate) {
  root.render(
    <>
      <TooltipHost />
      {update && <ExampleCanvas update={update} />}
    </>,
  );
}

function handleMessage(event: MessageEvent<PreviewUpdate>) {
  if (
    event.source === parent &&
    event.origin === origin &&
    event.data?.type === 'kit-preview:update'
  ) {
    render(event.data);
  }
}

// The page's search shortcuts keep working while the focus is in an example: the page hears of the keys it would have heard.
function forwardShortcut(event: KeyboardEvent) {
  if (!searchShortcut(event)) return;
  event.preventDefault();
  const key: PreviewKey = {
    type: 'kit-preview:key',
    key: event.key,
    metaKey: event.metaKey,
    ctrlKey: event.ctrlKey,
  };
  parent.postMessage(key, origin);
}

function cleanup() {
  window.removeEventListener('message', handleMessage);
  window.removeEventListener('pagehide', handlePageHide);
  window.removeEventListener('keydown', forwardShortcut);
  root.unmount();
}

function handlePageHide(event: PageTransitionEvent) {
  if (!event.persisted) cleanup();
}

// Register before the iframe load event tells the parent to send its first update.
window.addEventListener('message', handleMessage);
window.addEventListener('pagehide', handlePageHide);
window.addEventListener('keydown', forwardShortcut);
import.meta.hot?.dispose(cleanup);
render();
