import {
  ChipRow,
  LinkProvider,
  ResourceChip,
  type ChipRowItem,
  type IconName,
  type LinkHandler,
  type LinkTarget,
  type PageLinkTarget,
} from '@omniviewdev/kit';
import styles from './ChipRow.examples.module.css';

const hrefOf = (target: PageLinkTarget) => {
  const params = Object.entries<string>(target.params ?? {}).map(
    ([key, value]) => `${key}=${value}`,
  );
  return `#/${target.page}${params.length === 0 ? '' : `?${params.join('&')}`}`;
};

// A handler that goes nowhere: the examples are about the row.
const QUIET: LinkHandler = { hrefOf, onOpen: () => undefined };

const chip = (kind: string, name: string, icon: IconName, to?: LinkTarget): ChipRowItem => ({
  key: `${kind}:${name}`,
  label: name,
  chrome: 30,
  node: (
    <ResourceChip kind={kind} icon={icon} to={to}>
      {name}
    </ResourceChip>
  ),
});

const OWNERS: readonly ChipRowItem[] = [
  chip('Process', 'indexer', 'activity', { page: 'processes', params: { name: 'indexer' } }),
  chip('Library', 'libcrypto', 'blocks', { page: 'libraries', params: { name: 'libcrypto' } }),
  {
    key: 'memory',
    label: 'Shared memory',
    node: <span className={styles.fact}>Shared memory</span>,
  },
  chip('Account', 'Token', 'shield-check', { page: 'accounts', params: { name: 'root' } }),
];

/** Room for all of them: they sit one after the other, each at the width it has, and a run of text is an item like a chip. */
export const Fits = () => (
  <div className={styles.wide}>
    <LinkProvider handler={QUIET}>
      <ChipRow items={OWNERS} />
    </LinkProvider>
  </div>
);

/** A box too narrow for all of them: the chips that fit keep their width and the rest are one +N chip, named with the labels of the ones it says. Hover or focus it for the list, links included; Down arrow, Enter or Space takes the focus into the list. */
export const Overflowing = () => (
  <div className={styles.narrow}>
    <LinkProvider handler={QUIET}>
      <ChipRow items={OWNERS} />
    </LinkProvider>
  </div>
);

/** One chip longer than the box: it gives way, in the middle of its name, and nothing is hidden. The chip is a link, and a link gives way as the chip does. */
export const OneLongChip = () => (
  <div className={styles.tight}>
    <LinkProvider handler={QUIET}>
      <ChipRow
        items={[
          chip('Process', 'quarterly-report-for-the-reconciliation-team-7x5nx', 'activity', {
            page: 'processes',
            params: { name: 'quarterly-report' },
          }),
        ]}
      />
    </LinkProvider>
  </div>
);
