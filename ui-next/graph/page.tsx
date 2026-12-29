import { Button, Notice, requestEntry, Stack } from '@omniviewdev/kit';
import {
  lazy,
  Suspense,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentType,
  type LazyExoticComponent,
  type RefObject,
} from 'react';
import { PlacementBoundary } from '../page/PlacementBoundary';
import type { HostPageDefinition, HostPageProps } from '../plugins/host/hostPages';
import { PlaceholderPage } from '../plugins/host/pages/PlaceholderPage';
import { useReportSettled } from '../shell/tabs/settle';
import {
  COULD_NOT_LOAD,
  COULD_NOT_LOAD_HINT,
  FAILED_TO_DISPLAY,
  PAGE,
  RELOAD_WINDOW,
  RETRY,
  STYLES_NOT_LOADED_HINT,
} from './pageWords';
import { GRAPH_PAGE, titleOf } from './route';

// What the window needs of the Graph page to register it and to restore a tab of it: the page's id, name, icon and layout, what a tab says for a route (`route.ts`), and the loading of its body. The body, with the model, the views, the language and
// every string it says, is `body.ts`, a chunk of the build that the window fetches when a Graph tab is first drawn (README.md, "Loading"). Nothing in this file imports from it, and `lazy.test.ts` keeps it so.

/** What `lazyBody` makes of the fetch of the body: the page that a tab draws, and that it says for itself when it has drawn. */
export type LazyBody = Pick<HostPageDefinition, 'Page' | 'settlesItself'>;

/** The page's definition for the window, drawn by `body.Page`: registered with `registerHostPage`. Several tabs may show it, each with a model of its own; it is offered in a build that has a history (`unavailable`), and a tab of it is named for the resource it shows. */
export function graphPageOf(
  body: LazyBody,
  unavailable: () => string | undefined,
): HostPageDefinition {
  return {
    id: GRAPH_PAGE,
    title: PAGE,
    icon: 'network',
    singleton: false,
    layout: 'split',
    followsRoute: true,
    titleOf,
    unavailable,
    ...body,
  };
}

/** What the body's chunk gives: the page, as its default export (the shape `lazy` reads). */
export type BodyModule = { readonly default: ComponentType<HostPageProps> };

const LAYER = '[data-page-layer]';

/** The window's own reload (`main.tsx` reloads it the same way): the document is loaded again, with the page's code asked for anew. */
const reloadWindow = (): void => {
  window.location.reload();
};

/** Whether the keyboard is still the page's to give back: nothing has it, or it is in the page. A person who moved it to the sidebar or the palette keeps it there. */
function keyboardIsFree(layer: Element): boolean {
  const { activeElement: active, body } = layer.ownerDocument;
  return active === null || active === body || layer.contains(active);
}

/** The page the keyboard was in when Retry was pressed: the button that had it is gone when the body or the next failure has drawn, and what the page's entry gave it is the page's to give back (`usePageEntry`). */
type Return = RefObject<Element | null>;

/** Drawn with the body, in the commit that shows it: says the page has drawn, and gives the keyboard back to the page's entry target. */
function Arrived({ returnRef }: { readonly returnRef: Return }) {
  useReportSettled(true);
  useLayoutEffect(() => {
    const layer = returnRef.current;
    returnRef.current = null;
    return layer !== null && keyboardIsFree(layer) ? requestEntry(layer) : undefined;
  }, [returnRef]);
  return null;
}

/**
 * Whether a chunk failed for its stylesheet: Vite's preload helper rejects with `Unable to preload CSS for <url>` (and says `vite:preloadError` first), after it has marked the stylesheet as seen, so a new attempt skips it and would mount the page with no styles.
 * Only a new document asks for it again.
 */
const lostItsStyles = (error: unknown): boolean =>
  error instanceof Error && error.message.startsWith('Unable to preload CSS for ');

/** The page's second failure, and each after it: Retry again, or reload the window, which loads the page's code with a new document. With no `retry` (the styles did not load) only the reload is offered. */
function CouldNotLoad({
  retry,
  reload,
  returnRef,
}: {
  readonly retry: (() => void) | undefined;
  readonly reload: () => void;
  readonly returnRef: Return;
}) {
  useReportSettled(true);
  const lane = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const layer = returnRef.current;
    returnRef.current = null;
    if (layer !== null && keyboardIsFree(layer)) {
      lane.current?.querySelector('button')?.focus({ preventScroll: true });
    }
  }, [returnRef]);
  return (
    <div ref={lane}>
      <Stack pad={16}>
        <Notice
          tone="error"
          live="alert"
          title={COULD_NOT_LOAD}
          actions={
            <>
              {retry === undefined ? null : (
                <Button size="row" onClick={retry}>
                  {RETRY}
                </Button>
              )}
              <Button size="row" onClick={reload}>
                {RELOAD_WINDOW}
              </Button>
            </>
          }
        >
          {retry === undefined ? STYLES_NOT_LOADED_HINT : COULD_NOT_LOAD_HINT}
        </Notice>
      </Stack>
    </div>
  );
}

/** The first failure: the host's own failed state for a page, with its Retry. */
function FailedToDisplay({ retry }: { readonly retry: () => void }) {
  useReportSettled(true);
  return (
    <PlaceholderPage title={PAGE} state={{ kind: 'failed', message: FAILED_TO_DISPLAY, retry }} />
  );
}

/**
 * The page that draws the body once `load` has fetched it: the kit's loading state under the page's name while it comes, and the host's failed state with Retry when it cannot be had or draws nothing but a failure. It settles when the body or the failure has
 * drawn (`settlesItself`), never while it waits.
 *
 * The tabs of a window share one `lazy`, so that a tab opened after the body arrived draws it in its first render and the tabs that ask together make one request. A `lazy` that failed keeps its failure, and an engine may keep the module that failed; so Retry
 * makes a new one (once for all the tabs that press it), and the second failure offers to reload the window as well.
 */
export function lazyBody(
  load: () => Promise<BodyModule>,
  reload: () => void = reloadWindow,
): LazyBody {
  let current: LazyExoticComponent<ComponentType<HostPageProps>>;
  let status: 'pending' | 'loaded' | 'failed';
  // Once a stylesheet of the body has failed, no attempt in this document can load it again.
  let stylesLost = false;
  const fresh = (): LazyExoticComponent<ComponentType<HostPageProps>> => {
    status = 'pending';
    const made = lazy(async () => {
      try {
        const module = await load();
        if (current === made) {
          status = 'loaded';
        }

        return module;
      } catch (error) {
        stylesLost ||= lostItsStyles(error);
        if (current === made) {
          status = 'failed';
        }

        throw error;
      }
    });
    current = made;
    return made;
  };

  fresh();

  return {
    settlesItself: true,
    Page: function LazyBody(props: HostPageProps) {
      const [Body, setBody] = useState(() => current);
      const [retries, setRetries] = useState(0);
      const returnRef = useRef<Element | null>(null);
      const again = (retry: () => void) => () => {
        returnRef.current = document.activeElement?.closest(LAYER) ?? null;
        const next = status === 'failed' ? fresh() : current;
        setBody(() => next);
        setRetries((count) => count + 1);
        retry();
      };

      return (
        <PlacementBoundary
          placement={`host page ${GRAPH_PAGE} body`}
          fallback={(retry, error) => {
            if (stylesLost || lostItsStyles(error)) {
              return <CouldNotLoad retry={undefined} reload={reload} returnRef={returnRef} />;
            }

            return retries === 0 ? (
              <FailedToDisplay retry={again(retry)} />
            ) : (
              <CouldNotLoad retry={again(retry)} reload={reload} returnRef={returnRef} />
            );
          }}
        >
          <Suspense fallback={<PlaceholderPage title={PAGE} state={{ kind: 'loading' }} />}>
            <Body {...props} />
            <Arrived returnRef={returnRef} />
          </Suspense>
        </PlacementBoundary>
      );
    },
  };
}
