import {
  Button,
  KeyValue,
  SectionCard,
  SLOW_PENDING_MS,
  usePendingVisible,
} from '@omniviewdev/kit';
import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useReducer,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import type { DetailScope } from './detailScope';
import { useShown } from './useShown';
import {
  EXTENSION_INPUT_CHANGED,
  type ExtensionBinding,
  type ExtensionDemand,
  type ExtensionPlacement,
} from '../extensions/extensionAuthority';
import { linkedOfferOf, pluginOf } from '../extensions/extensionDeclarations';
import {
  evaluateExtensionFeature,
  type ExtensionFeatureResult,
} from '../extensions/extensionFeature';
import { besides, ownMark } from '../notices/notices';
import styles from './DetailOutlets.module.css';

type Result = ExtensionFeatureResult | 'failed';
type DetailInvocation = { readonly demand: ExtensionDemand; readonly settled: Promise<Result> };

/** Start exactly once, at the demand site, not in a result component's (potentially replayed) effect. */
function invokeDetailFeature(scope: DetailScope, demand: ExtensionDemand): DetailInvocation {
  return {
    demand,
    settled: evaluateExtensionFeature(scope.authority, demand).catch(() => 'failed' as const),
  };
}

/** A text of one line: cut at its end, and whole in the kit's tip, by the keyboard too while it is cut. */
function Cut({
  text,
  className,
}: {
  readonly text: string;
  readonly className: string | undefined;
}) {
  const reach = useCallback((element: HTMLSpanElement | null) => {
    if (element === null) {
      return undefined;
    }

    const measure = () => {
      if (element.scrollWidth > element.clientWidth + 1) {
        element.tabIndex = 0;
      } else {
        element.removeAttribute('tabindex');
      }
    };

    measure();
    const observer =
      typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure);
    observer?.observe(element);
    return () => {
      observer?.disconnect();
    };
  }, []);
  return (
    <span ref={reach} className={className} data-ov-clip="">
      {text}
    </span>
  );
}

/** The token and not the presence of a React element decides whether even an error may be displayed. */
function ScalarAnswer({
  scope,
  invocation,
  label,
  line,
  onRetry,
}: {
  readonly scope: DetailScope;
  readonly invocation: DetailInvocation;
  readonly label: string;
  readonly line: boolean;
  readonly onRetry?: () => void;
}) {
  const { authority } = scope;
  const { demand, settled } = invocation;
  const [result, setResult] = useState<Result>();
  const announced = usePendingVisible(result === undefined, { minVisibleMs: 0 });
  const slow = usePendingVisible(result === undefined, {
    delayMs: SLOW_PENDING_MS,
    minVisibleMs: 0,
  });
  const subscribe = useCallback(
    (notify: () => void) => {
      demand.signal.addEventListener('abort', notify);
      return () => {
        demand.signal.removeEventListener('abort', notify);
      };
    },
    [demand],
  );
  const aborted = useSyncExternalStore(subscribe, () => demand.signal.aborted);
  useLayoutEffect(() => {
    let mounted = true;
    const current = () => mounted && scope.current() && authority.current(demand);
    if (!current()) {
      return;
    }

    void settled.then((result) => {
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

  return (
    <div className={styles.result}>
      <div role="group" aria-label={label} aria-busy={result === undefined}>
        {result !== undefined &&
          result !== 'failed' &&
          'value' in result &&
          (line ? (
            <span className={styles.answer}>
              <Cut className={styles.answerLabel} text={result.label} />
              <Cut className={styles.answerValue} text={String(result.value)} />
            </span>
          ) : (
            <KeyValue rows={[{ label: result.label, value: result.value }]} />
          ))}
      </div>
      <span role="status" aria-label={label} aria-atomic="true">
        {result === undefined
          ? slow
            ? 'Still loading…'
            : announced
              ? 'Loading…'
              : ''
          : result === 'failed'
            ? 'Information unavailable.'
            : ''}
      </span>
      {result === 'failed' && onRetry && (
        <>
          {' '}
          <Button size="compact" onClick={onRetry}>
            Retry
          </Button>
        </>
      )}
    </div>
  );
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
        if (
          token.signal.reason === EXTENSION_INPUT_CHANGED &&
          scope.current() &&
          authority.eligible(placement).includes(binding)
        ) {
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

export function DetailFact({
  scope,
  placement,
  binding,
  label,
  by,
  refreshes,
  within,
}: {
  readonly scope: DetailScope;
  readonly placement: ExtensionPlacement;
  readonly binding: ExtensionBinding;
  readonly label: string;
  /** The page's count of the person's Refresh: the card is asked again when it changes. */
  readonly refreshes: number;
  /** The plugin the card is of, said on it: a card at a point of the host is beside no name of the page's plugin. */
  readonly by?: string | undefined;
  /** Set where the answer stands in a frame of its plugin that another draws, and not in a card of its own: `line` while a panel stands below it, so that a late or long answer moves nothing. */
  readonly within?: 'line' | 'padded' | undefined;
}) {
  const [attempt, retry] = useReducer((n: number) => n + 1, 0);
  // Retry takes its button away: the focus stays on the card.
  const body = useRef<HTMLDivElement>(null);
  const again = () => {
    body.current?.focus({ preventScroll: true });
    retry();
  };

  const observation = useMemo(
    () => observeFact(scope, placement, binding),
    [scope, placement, binding],
  );
  // A card that reads links is asked again when what the host read of them changes.
  const { authority, visit } = scope;
  const subscribeLinked = useCallback(
    (notify: () => void) => authority.subscribeLinked(notify),
    [authority],
  );
  const linked = useSyncExternalStore(subscribeLinked, () =>
    linkedOfferOf(binding.declaration) ? authority.linkedAnswer(visit, binding) : undefined,
  );
  // A window that is hidden ends the demand, and the card is asked again when it is seen.
  const shown = useShown();
  useLayoutEffect(
    () => observation.start(retry),
    [observation, attempt, retry, linked, refreshes, shown],
  );
  const invocation = useSyncExternalStore(observation.subscribe, observation.snapshot);
  // What a screen reader calls the card says whose it is, as the card does.
  const meta = by === undefined ? undefined : besides(label, by);
  const named = meta === undefined ? label : `${label}, ${meta}`;
  const facts = (
    <div
      ref={body}
      tabIndex={-1}
      className={
        within === undefined ? undefined : within === 'line' ? styles.answerLine : styles.facts
      }
    >
      {invocation ? (
        <ScalarAnswer
          key={invocation.demand.generation}
          scope={scope}
          invocation={invocation}
          label={named}
          line={within === 'line'}
          onRetry={again}
        />
      ) : invocation === null ? (
        <span role="status" aria-label={named} aria-atomic="true">
          Information unavailable.{' '}
          <Button size="compact" onClick={again}>
            Retry
          </Button>
        </span>
      ) : (
        <div className={styles.result} role="group" aria-label={named} aria-busy="true" />
      )}
    </div>
  );
  if (within !== undefined) {
    return facts;
  }

  // Another plugin's card is marked as its tabs are; the page's own plugin's is not.
  return (
    <SectionCard title={label} mark={cardMark(scope, binding)} meta={meta} pad>
      {facts}
    </SectionCard>
  );
}

/** The mark of the card of another plugin than the page's. */
export function cardMark(scope: DetailScope, binding: ExtensionBinding) {
  const contributor = pluginOf(binding.offer);
  return contributor === scope.owner ? undefined : ownMark(scope.authority, contributor, 'box');
}
