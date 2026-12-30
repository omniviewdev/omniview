import { Button, KeyValue, Stack, Text, WizardSteps } from '@omniviewdev/kit';
import { useEffect, useRef } from 'react';
import { nameOf, type Product } from '../model';
import type { Page } from '../page';
import { STEPS, useAdding } from '../parts/adding';
import { takeFocus } from '../parts/focus';
import { GivesStrip } from '../parts/GivesStrip';
import { Scroller } from '../parts/Scroller';
import { SourceMark } from '../parts/SourceMark';
import type { Step } from '../state';
import type { Datasource } from '../types';
import styles from './Cards.module.css';

/** The four steps as a wizard: one at a time, with what was chosen so far beside it. */
export function Wizard({
  page,
  onSaved,
}: {
  readonly page: Page;
  readonly onSaved: (made: Datasource, product: Product) => void;
}) {
  const adding = useAdding(page, onSaved);
  const { draft, product, step } = adding;
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    takeFocus(heading.current);
  }, [step]);

  return (
    <div className={styles.wizard}>
      <Scroller store={page.store} at={`adding:${step}`} className={styles.scroll}>
        <div className={styles.top}>
          <Button variant="ghost" icon="arrow-left" onClick={adding.leave}>
            Sources
          </Button>
          <WizardSteps
            label="Steps"
            steps={STEPS}
            current={step}
            onSelect={
              draft.saving || page.busy
                ? undefined
                : (id) => {
                    adding.go(id as Step);
                  }
            }
          />
        </div>
        <div className={styles.columns}>
          <div className={styles.step}>
            <Stack gap={12}>
              <h2 ref={heading} tabIndex={-1} className={styles.heading}>
                {adding.title}
              </h2>
              {adding.body}
            </Stack>
          </div>
          {product === undefined || step === 'type' ? null : (
            <aside className={styles.aside} aria-label="So far">
              <div className={styles.asideHead}>
                <SourceMark icon={page.iconOf(product)} />
                <span>
                  <strong>
                    <bdi>{nameOf(draft.name)}</bdi>
                  </strong>
                  {adding.maker === undefined ? null : (
                    <Text as="p" variant="caption" tone="muted">
                      {adding.maker}
                    </Text>
                  )}
                  {product.type === undefined ? null : (
                    <Text as="p" variant="caption" tone="muted">
                      {nameOf(product.type.description)}
                    </Text>
                  )}
                </span>
              </div>
              <KeyValue
                labelWidth={96}
                rows={[
                  { label: 'Gives', value: <GivesStrip gives={adding.gives} /> },
                  { label: 'Address', value: adding.address, mono: true },
                  { label: 'Sign-in', value: adding.signs },
                  { label: 'Test', value: adding.tested },
                  { label: 'Used by', value: adding.shared },
                ]}
              />
            </aside>
          )}
        </div>
      </Scroller>
      <div className={styles.wizardFoot}>
        <Button
          onClick={adding.cancel}
          disabledReason={draft.saving && !page.asking ? 'Working' : undefined}
        >
          Cancel
        </Button>
        {adding.back}
        {adding.actions}
      </div>
    </div>
  );
}
