import { Button, KeyValue, SectionCard, SLOW_PENDING_MS, usePendingVisible } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useReducer, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { DetailScope } from './detailScope';
import { EXTENSION_INPUT_CHANGED, type ExtensionBinding, type ExtensionDemand, type ExtensionPlacement } from './extensionAuthority';
import { linkedOfferOf, pluginOf } from './extensionDeclarations';
import { evaluateExtensionFeature, type ExtensionFeatureResult } from './extensionFeature';
import { besides, ownMark } from './notices';
import styles from './DetailOutlets.module.css';

type Result = ExtensionFeatureResult | 'failed';
type DetailInvocation = { readonly demand: ExtensionDemand; readonly settled: Promise<Result> };

/** Start exactly once, at the demand site, not in a result component's (potentially replayed) effect. */
function invokeDetailFeature(scope: DetailScope, demand: ExtensionDemand): DetailInvocation {
  return { demand, settled: evaluateExtensionFeature(scope.authority, demand).catch(() => 'failed' as const) };
}

/** The token and not the presence of a React element decides whether even an error may be displayed. */
function ScalarAnswer({ scope, invocation, label, onRetry }: { readonly scope: DetailScope; readonly invocation: DetailInvocation; readonly label: string; readonly onRetry?: () => void }) {
  const { authority } = scope;
  const { demand, settled } = invocation;
  const [result, setResult] = useState<Result>();
  const announced = usePendingVisible(result === undefined, { minVisibleMs: 0 });
  const slow = usePendingVisible(result === undefined, { delayMs: SLOW_PENDING_MS, minVisibleMs: 0 });
  const subscribe = useCallback((notify: () => void) => {
    demand.signal.addEventListener('abort', notify);
    return () => {
      demand.signal.removeEventListener('abort', notify);
    };
  }, [demand]);
  const aborted = useSyncExternalStore(subscribe, () => demand.signal.aborted);
  useLayoutEffect(() => {
    let mounted = true;
    const current = () => mounted && scope.current() && authority.current(demand);
    if (!current()) {
      return;
    }

    void settled.then(result => {
      if (current()) {
        setResult(result);
      }
    });
    return () => {
      mounted = false;
    };
  }, [authority, scope, demand, settled]);
  if (aborted || !scope.current() || !authority.current(demand)) {
    return null;
  }

  return <div className={styles.result}>
    <div role="group" aria-label={label} aria-busy={result === undefined}>
      {result !== undefined && result !== 'failed' && 'value' in result && <KeyValue rows={[{ label: result.label, value: result.value }]} />}
    </div>
    <span role="status" aria-label={label} aria-atomic="true">{result === undefined ? (slow ? 'Still loading…' : announced ? 'Loading…' : '') : result === 'failed' ? 'Information unavailable.' : ''}</span>
    {result === 'failed' && onRetry && <> <Button size="compact" onClick={onRetry}>Retry</Button></>}
  </div>;
}

/** React reads the committed demand; creating or retrying a fact never starts code during render. */
function observeFact(scope: DetailScope, placement: ExtensionPlacement, binding: ExtensionBinding) {
  let invocation: DetailInvocation | null | undefined;
  let listener: (() => void) | undefined;
  const publish = (next: typeof invocation) => {
    if (invocation !== next) {
      invocation = next;
      listener?.();
    }
  };

  return {
    snapshot: () => invocation,
    subscribe(notify: () => void) {
      listener = notify;
      return () => {
        listener = undefined;
      };
    },
    start(retry: () => void) {
      if (!scope.current()) {
        return;
      }

      const { authority } = scope;
      const token = authority.beginDemand(placement, binding);
      if (!token) {
        publish(null);
        return;
      }

      const obsolete = () => {
        // A new projection on the same ready object needs a fresh fact. A withdrawn placement must not come back.
        if (token.signal.reason === EXTENSION_INPUT_CHANGED && scope.current() && authority.eligible(placement).includes(binding)) {
          publish(undefined);
          retry();
        } else {
          publish(null);
        }
      };

      token.signal.addEventListener('abort', obsolete, { once: true });
      const next = invokeDetailFeature(scope, token);
      if (!token.signal.aborted) {
        publish(next);
      }

      return () => {
        token.signal.removeEventListener('abort', obsolete);
        authority.endDemand(token);
      };
    },
  };
}

export type CardFrame = { readonly framed: boolean; readonly actions: ReactNode; readonly parts: ReactNode };

export function DetailFact({ scope, placement, binding, label, by, refreshes, frame }: {
  readonly scope: DetailScope; readonly placement: ExtensionPlacement; readonly binding: ExtensionBinding; readonly label: string;
  /** The page's count of the person's Refresh: the card is asked again when it changes. */
  readonly refreshes: number;
  /** The plugin the card is of, said on it: a card at a point of the host is beside no name of the page's plugin. */
  readonly by?: string | undefined;
  /** What the plugin's panels add to its first card, under its facts: the parts, the one menu of the frame, and whether there is a part at all. */
  readonly frame?: CardFrame | undefined;
}) {
  const [attempt, retry] = useReducer((n: number) => n + 1, 0);
  // Retry takes its button away: the focus stays on the card.
  const body = useRef<HTMLDivElement>(null);
  const again = () => {
    body.current?.focus({ preventScroll: true });
    retry();
  };

  const observation = useMemo(() => observeFact(scope, placement, binding), [scope, placement, binding]);
  // A card that reads links is asked again when what the host read of them changes.
  const { authority, visit } = scope;
  const subscribeLinked = useCallback((notify: () => void) => authority.subscribeLinked(notify), [authority]);
  const linked = useSyncExternalStore(subscribeLinked, () => (linkedOfferOf(binding.declaration) ? authority.linkedAnswer(visit, binding) : undefined));
  useLayoutEffect(() => observation.start(retry), [observation, attempt, retry, linked, refreshes]);
  const invocation = useSyncExternalStore(observation.subscribe, observation.snapshot);
  // What a screen reader calls the card says whose it is, as the card does.
  const meta = by === undefined ? undefined : besides(label, by);
  const named = meta === undefined ? label : `${label}, ${meta}`;
  // Another plugin's card is marked as its tabs are; the page's own plugin's is not.
  const contributor = pluginOf(binding.offer);
  const mark = contributor === scope.owner ? undefined : ownMark(authority, contributor, 'box');
  const framed = frame?.framed === true;
  return <SectionCard title={label} mark={mark} meta={meta} pad={!framed} actions={framed ? frame.actions : undefined}><div ref={body} tabIndex={-1} className={framed ? styles.facts : undefined}>{invocation
    ? <ScalarAnswer key={invocation.demand.generation} scope={scope} invocation={invocation} label={named} onRetry={again} />
    : invocation === null ? <span role="status" aria-label={named} aria-atomic="true">Information unavailable. <Button size="compact" onClick={again}>Retry</Button></span>
      : <div className={styles.result} role="group" aria-label={named} aria-busy="true" />}
  </div>{frame?.parts}</SectionCard>;
}
