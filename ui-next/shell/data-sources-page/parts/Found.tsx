import { Button, Stack } from '@omniviewdev/kit';
import { useId } from 'react';
import type { Found } from '../found';
import { givesOf, makerOf, nameOf, productName } from '../model';
import type { Page } from '../page';
import styles from './Found.module.css';
import { SourceMark } from './SourceMark';

const NO_ADDRESS = 'no address outside the cluster';

export const titleOf = ({ product, about }: Found): string => `${productName(product)} in ${nameOf(about.name)}`;

/** Where the connection holds it, and what of it would be contacted: what is the cluster's is drawn as text. Plain HTTP says so. */
const placeOf = ({ where, address }: Found): string => `${nameOf(where)}, ${address === '' ? NO_ADDRESS : nameOf(address.replace(/^https:\/\//, ''))}`;

/** What was found, under the cards: each with where it is, to use or to hide. */
export function FoundStrip({ page }: { readonly page: Page }) {
  const title = useId();
  return page.found.length === 0 ? null : (
    <section className={styles.found} aria-labelledby={title}>
      <div className={styles.head}>
        <h2 id={title} className={styles.title}>Found in your connections</h2>
        <Button size="compact" variant="ghost" onClick={() => {
          page.hideFound(page.found);
        }}>Hide</Button>
      </div>
      <ul className={styles.list}>
        {page.found.map((each) => (
          <li key={each.key} className={styles.row}>
            <SourceMark icon={page.iconOf(each.product)} size={24} />
            <span className={styles.words}>
              <strong><bdi>{titleOf(each)}</bdi></strong>
              <small><bdi>{placeOf(each)}</bdi></small>
              {makerOf(each.product) === undefined ? null : <small>{makerOf(each.product)}</small>}
            </span>
            <Button size="compact" onClick={() => {
              page.takeFound(each);
            }}>Use it</Button>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** One of them, beside the Workbench's list: what it looks like, where it is and what would be contacted. */
export function FoundView({ page, found }: { readonly page: Page; readonly found: Found }) {
  const title = useId();
  const maker = makerOf(found.product);
  const kinds = givesOf(found.product.type?.kinds ?? []).map(({ label }) => label).join(', ');
  return (
    <section aria-labelledby={title}>
      <Stack gap={16}>
        <h2 id={title} className={styles.title}>{titleOf(found)}</h2>
        <dl className={styles.facts}>
          <dt>Looks like</dt>
          <dd>{maker === undefined ? productName(found.product) : `${productName(found.product)} ${maker}`}</dd>
          <dt>Where</dt>
          <dd><bdi>{nameOf(found.where)}</bdi></dd>
          <dt>Would contact</dt>
          <dd><bdi>{found.address === '' ? 'No address outside the cluster' : nameOf(found.address)}</bdi></dd>
          <dt>Would give</dt>
          <dd>{`${kinds} for ${nameOf(found.about.name)}`}</dd>
        </dl>
        <div className={styles.actions}>
          <Button variant="primary" onClick={() => {
            page.takeFound(found);
          }}>Use it</Button>
          <Button onClick={() => {
            page.hideFound([found]);
          }}>Hide</Button>
        </div>
      </Stack>
    </section>
  );
}
