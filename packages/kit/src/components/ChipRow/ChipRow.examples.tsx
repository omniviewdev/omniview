import { ChipRow, LinkProvider, ResourceChip, type ChipRowItem, type IconName, type LinkHandler, type LinkTarget } from '@omniviewdev/kit';
import styles from './ChipRow.examples.module.css';

const hrefOf = (target: LinkTarget) => {
  const params = Object.entries<string>(target.params ?? {}).map(([key, value]) => `${key}=${value}`);
  return `#/${target.page}${params.length === 0 ? '' : `?${params.join('&')}`}`;
};

// A handler that goes nowhere: the examples are about the row.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

const chip = (kind: string, name: string, icon: IconName, to?: LinkTarget): ChipRowItem => ({
  key: `${kind}:${name}`,
  label: name,
  node: (
    <ResourceChip kind={kind} icon={icon} to={to}>
      {name}
    </ResourceChip>
  ),
});

const SOURCES: readonly ChipRowItem[] = [
  chip('Secret', 'orders-tls', 'key-round', { page: 'secrets', params: { name: 'orders-tls' } }),
  chip('ConfigMap', 'ca-bundle', 'file-cog', { page: 'configs', params: { name: 'ca-bundle' } }),
  { key: 'fields', label: 'Object fields', node: <span className={styles.fact}>Object fields</span> },
  chip('Service account', 'Token', 'shield-check', { page: 'accounts', params: { name: 'orders' } }),
];

/** Room for all of them: they sit one after the other, each at the width it has, and a run of text is an item like a chip. */
export const Fits = () => (
  <div className={styles.wide}>
    <LinkProvider handler={QUIET}>
      <ChipRow items={SOURCES} />
    </LinkProvider>
  </div>
);

/** A box too narrow for all of them: the chips that fit keep their width and the rest are one +N chip, named with the labels of the ones it says. Hover or focus it for the list, links included. */
export const Overflowing = () => (
  <div className={styles.narrow}>
    <LinkProvider handler={QUIET}>
      <ChipRow items={SOURCES} />
    </LinkProvider>
  </div>
);

/** One chip longer than the box: it gives way, in the middle of its name, and nothing is hidden. */
export const OneLongChip = () => (
  <div className={styles.tight}>
    <LinkProvider handler={QUIET}>
      <ChipRow items={[chip('Secret', 'orders-credentials-for-the-reconciliation-worker-7x5nx', 'key-round', { page: 'secrets', params: { name: 'orders-credentials' } })]} />
    </LinkProvider>
  </div>
);
