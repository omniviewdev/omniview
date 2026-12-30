import { Button, Icon, Stack, Text } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import { nameOf, type Product } from '../model';
import type { Page } from '../page';
import { STEPS, useAdding } from '../parts/adding';
import { takeFocus } from '../parts/focus';
import { Scroller } from '../parts/Scroller';
import { SourceMark } from '../parts/SourceMark';
import type { Datasource } from '../types';
import styles from './SourceWorkbench.module.css';

/** The same four steps in place: one page, whose parts close as they are done, each with a way to change it. */
export function Setup({
  page,
  onSaved,
}: {
  readonly page: Page;
  readonly onSaved: (made: Datasource, product: Product) => void;
}) {
  const adding = useAdding(page, onSaved);
  const { draft, product, step, summaries } = adding;
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    takeFocus(heading.current);
  }, [step]);
  const at = STEPS.findIndex((each) => each.id === step);

  return (
    <div className={styles.setup}>
      <Scroller store={page.store} at={`adding:${step}`} className={styles.body} scrolls="pane">
        <div className={styles.head}>
          {product === undefined ? (
            <Icon name="circle-dashed" size={20} />
          ) : (
            <SourceMark icon={page.iconOf(product)} />
          )}
          <h2 className={styles.title} data-ov-clip="">
            <bdi>{product === undefined ? 'New source' : nameOf(draft.name)}</bdi>
          </h2>
          {adding.maker === undefined ? null : (
            <Text variant="caption" tone="muted">
              {adding.maker}
            </Text>
          )}
        </div>
        {STEPS.map((each, index) => {
          const state = index === at ? 'now' : index < at ? 'done' : 'later';
          return (
            <section
              key={each.id}
              className={styles.part}
              data-state={state}
              aria-label={each.label}
            >
              <div className={styles.partHead}>
                <span className={styles.number} aria-hidden="true">
                  {state === 'done' ? <Icon name="check" size={12} /> : index + 1}
                </span>
                <h3
                  ref={state === 'now' ? heading : undefined}
                  tabIndex={state === 'now' ? -1 : undefined}
                  className={styles.partTitle}
                >
                  {each.label}
                </h3>
                {state === 'done' ? (
                  <>
                    <span className={styles.summary} data-ov-clip="">
                      {summaries[each.id]}
                    </span>
                    <Button
                      size="compact"
                      variant="ghost"
                      disabledReason={draft.saving || page.busy ? 'Working' : undefined}
                      onClick={() => {
                        adding.go(each.id);
                      }}
                    >
                      Change
                    </Button>
                  </>
                ) : null}
              </div>
              {state === 'now' ? (
                <div className={styles.partBody}>
                  <Stack gap={12}>
                    {each.id === 'test' ? (
                      <Text as="p" variant="title">
                        {adding.title}
                      </Text>
                    ) : null}
                    {adding.body}
                    <div className={styles.go}>{adding.actions}</div>
                  </Stack>
                </div>
              ) : null}
            </section>
          );
        })}
      </Scroller>
      <div className={styles.foot}>
        <Button
          onClick={adding.cancel}
          disabledReason={draft.saving && !page.asking ? 'Working' : undefined}
        >
          Cancel
        </Button>
      </div>
    </div>
  );
}
