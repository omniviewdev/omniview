import { Button, Stack, Text, tip } from '@omniviewdev/kit';
import { useId, useState } from 'react';
import type { Found } from '../found';
import { givesOf, makerOf, productName, wholeOf } from '../model';
import type { Page } from '../page';
import styles from './Found.module.css';
import { SourceMark } from './SourceMark';

/** Why there is no address: what was read says that only the cluster reaches it, or nothing says. */
const unreached = ({ inside }: Found): string =>
  inside ? 'only inside the cluster' : 'address not known';

export const titleOf = ({ product, called }: Found): string =>
  `${productName(product)} in ${called}`;

/** The findings shown until all are asked for. */
const FIRST = 5;

/** The first of them, and the button that shows the rest. */
export function useFirst(found: readonly Found[]) {
  const [all, setAll] = useState(false);
  return {
    shown: all ? found : found.slice(0, FIRST),
    rest:
      all || found.length <= FIRST ? null : (
        <Button
          size="compact"
          variant="ghost"
          onClick={() => {
            setAll(true);
          }}
        >{`Show all ${String(found.length)}`}</Button>
      ),
  };
}

/** Where the connection holds it, and what of it would be contacted: what is the cluster's is drawn as text. Plain HTTP says so. */
export const placeOf = (found: Found): string =>
  `${wholeOf(found.where)}, ${found.address === '' ? unreached(found) : wholeOf(found.address.replace(/^https:\/\//, ''))}`;

/** Whether anything is to be said of what was found. */
export const saysFound = (page: Page): boolean =>
  page.found.length > 0 || page.foundHidden > 0 || page.foundMore || page.notLookedAt.length > 0;

/** What can be said beside the findings: that there are more, and that some were hidden, which brings them back. */
export function FoundRest({ page }: { readonly page: Page }) {
  return (
    <>
      {page.foundMore ? (
        <Text as="span" variant="caption" tone="muted">
          More were found.
        </Text>
      ) : null}
      {page.notLookedAt.length === 0 ? null : (
        <span {...tip('What it holds was not read here.')}>
          <Text
            as="span"
            variant="caption"
            tone="muted"
          >{`Not looked at: ${page.notLookedAt.join(', ')}`}</Text>
        </span>
      )}
      {page.foundHidden === 0 ? null : (
        <Button
          size="compact"
          variant="ghost"
          onClick={() => {
            page.showFound();
          }}
        >{`Hidden ${String(page.foundHidden)}`}</Button>
      )}
    </>
  );
}

/** What was found, under the cards: each with where it is, to use or to hide. */
export function FoundStrip({ page }: { readonly page: Page }) {
  const title = useId();
  const { shown, rest } = useFirst(page.found);
  return !saysFound(page) ? null : (
    <section className={styles.found} aria-labelledby={title}>
      <div className={styles.head}>
        <h2 id={title} className={styles.title}>
          Found in your connections
        </h2>
        <FoundRest page={page} />
      </div>
      <ul className={styles.list}>
        {shown.map((each) => (
          <li key={each.key} className={styles.row}>
            <SourceMark icon={page.iconOf(each.product)} size={24} />
            <span className={styles.words}>
              <strong>
                <bdi>{titleOf(each)}</bdi>
              </strong>
              <small>
                <bdi>{placeOf(each)}</bdi>
              </small>
              {makerOf(each.product) === undefined ? null : <small>{makerOf(each.product)}</small>}
            </span>
            <Button
              size="compact"
              variant="ghost"
              onClick={() => {
                page.hideFound(each);
              }}
            >
              Hide
            </Button>
            <Button
              size="compact"
              disabledReason={page.busy ? 'Working' : undefined}
              onClick={() => {
                page.takeFound(each);
              }}
            >
              Use it
            </Button>
          </li>
        ))}
      </ul>
      {rest}
    </section>
  );
}

/** One of them, beside the Workbench's list: what it looks like, where it is and what would be contacted. */
export function FoundView({ page, found }: { readonly page: Page; readonly found: Found }) {
  const title = useId();
  const maker = makerOf(found.product);
  const kinds = givesOf(found.product.type?.kinds ?? [])
    .map(({ label }) => label)
    .join(', ');
  return (
    <section aria-labelledby={title}>
      <Stack gap={16}>
        <h2 id={title} className={styles.title}>
          {titleOf(found)}
        </h2>
        <dl className={styles.facts}>
          <dt>Looks like</dt>
          <dd>
            {maker === undefined
              ? productName(found.product)
              : `${productName(found.product)} ${maker}`}
          </dd>
          <dt>Where</dt>
          <dd>
            <bdi>{wholeOf(found.where)}</bdi>
          </dd>
          <dt>Would contact</dt>
          <dd>
            <bdi>
              {found.address !== ''
                ? wholeOf(found.address)
                : found.inside
                  ? 'Only inside the cluster'
                  : 'Address not known'}
            </bdi>
          </dd>
          <dt>Would give</dt>
          <dd>{`${kinds} for ${found.called}`}</dd>
        </dl>
        <div className={styles.actions}>
          <Button
            variant="primary"
            disabledReason={page.busy ? 'Working' : undefined}
            onClick={() => {
              page.takeFound(found);
            }}
          >
            Use it
          </Button>
          <Button
            onClick={() => {
              page.hideFound(found);
            }}
          >
            Hide
          </Button>
        </div>
      </Stack>
    </section>
  );
}
