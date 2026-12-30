import { FormActions, ListRows, Status, Text, TooltipHost } from '@omniviewdev/kit';
import { useEffect, useId, useRef, useState } from 'react';
import { KEEP_EDITING, KEEP_RUNNING, sourceOf, visibleText } from '../../consent-ui/ConsentDetails';
import type { ActionConfirmProps } from '../../consent-ui/ConsentPage';
import { useSafeFocus } from '../../consent-ui/safeFocus';
import styles from './ActionConfirm.module.css';
import { useArmed } from './armed';
import { sameEnvironment } from '../shell/doubt';
import { Tiled } from './Tile';
import { useContentHeight } from './contentHeight';

type Props = Omit<ActionConfirmProps, 'request'> & {
  readonly request: Extract<ActionConfirmProps['request'], { readonly stage: 'end-operations' }>;
};

/** The question before an end of the app, a plugin or a connection cuts off running operations, and then the wait for them to stop. */
export function EndOperations({
  request: {
    connectionEnvironment,
    connectionName,
    connectionTile,
    title,
    label = '',
    operations,
    stopping,
    alsoEnds,
    unsaved,
    discards,
  },
  onDecision,
  refusedNos,
  onContentHeight,
}: Props) {
  const titleId = useId();
  const placeId = useId();
  const root = useRef<HTMLDivElement>(null);
  const header = useRef<HTMLElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  useContentHeight({ root, header, scroller }, onContentHeight);
  useSafeFocus(() => root.current?.querySelector<HTMLElement>('[data-ov-part="cancel"]'));
  // Only one more than ever begins the wait anew: a list that empties fast must not keep the command off.
  const [most, setMost] = useState(operations.length);
  if (operations.length > most) {
    setMost(operations.length);
  }

  const { isArmed, isHeld } = useArmed(String(most), refusedNos);
  const keep = unsaved ? KEEP_EDITING : KEEP_RUNNING;

  // The wait has no answer that takes it back.
  useEffect(() => {
    if (stopping) {
      return undefined;
    }

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        if (!isHeld) {
          onDecision(false);
        }
      }
    };

    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [stopping, isHeld, onDecision]);

  return (
    <div
      ref={root}
      className={styles.root}
      data-ov-inset=""
      data-ov-area="content"
      role="alertdialog"
      aria-labelledby={titleId}
      aria-describedby={placeId}
    >
      <header ref={header} className={styles.header}>
        <div id={titleId} className={styles.title}>
          <Text as="h1" variant="heading">
            {visibleText(title)}
          </Text>
        </div>
        <div id={placeId}>
          {/* What ends, which the title does not name. */}
          <Tiled
            tile={connectionName === '' ? undefined : connectionTile}
            environment={connectionEnvironment}
            name={connectionName}
          >
            {connectionName === '' ? null : <bdi>{visibleText(connectionName)}</bdi>}
          </Tiled>
        </div>
      </header>
      <div
        ref={scroller}
        className={styles.scroll}
        data-ov-scrolls="body"
        role="region"
        aria-label="Activity"
        data-ov-scroll-region=""
        tabIndex={0}
      >
        {operations.length > 0 && (
          <ListRows
            label="Running activity"
            rows={operations.map((operation, index) => {
              const name = visibleText(operation.title);
              const source = sourceOf(operation);
              return {
                id: String(index),
                title: <bdi>{name}</bdi>,
                detail:
                  operation.tile === undefined && operation.environment === undefined ? (
                    <bdi>{source}</bdi>
                  ) : (
                    <span className={styles.source}>
                      {operation.plugin === '' ? null : (
                        <>
                          <bdi>{visibleText(operation.plugin)}</bdi>
                          <span className={styles.between}> · </span>
                        </>
                      )}
                      <Tiled
                        tile={operation.tile}
                        // Said once, over the list, while it is the same of the same connection.
                        environment={
                          operation.where === connectionName &&
                          sameEnvironment(operation.environment, connectionEnvironment)
                            ? undefined
                            : operation.environment
                        }
                        brief
                        name={operation.where ?? ''}
                      >
                        <bdi className={styles.line}>{visibleText(operation.where ?? '')}</bdi>
                      </Tiled>
                    </span>
                  ),
                tip: `${name}, ${source}`,
                meta: <Status role="progress">{operation.state}</Status>,
              };
            })}
          />
        )}
        {discards.length > 0 && (
          <ListRows
            label="Unsaved changes"
            rows={discards.map((tab, index) => ({
              id: String(index),
              title: <bdi>{visibleText(tab)}</bdi>,
              tip: visibleText(tab),
            }))}
          />
        )}
        {alsoEnds !== '' && (
          <div className={styles.also}>
            <Text as="p" tone="muted">
              {operations.length + discards.length > 0 ? 'Also ends' : 'Ends'}: {alsoEnds}
            </Text>
          </div>
        )}
      </div>
      <footer className={styles.footer}>
        <FormActions
          cancel={
            stopping
              ? undefined
              : {
                  label: keep,
                  disabledReason: isHeld ? `Wait a moment to enable ${keep}` : undefined,
                  onSelect: () => {
                    onDecision(false);
                  },
                }
          }
          primary={{
            label,
            onSelect: () => {
              if (isArmed) {
                onDecision(true);
              }
            },
            disabledReason: isArmed ? undefined : `Wait a moment to enable ${label}`,
          }}
          tone="danger"
          autoFocus={stopping ? undefined : 'cancel'}
        />
      </footer>
      <TooltipHost />
    </div>
  );
}
