import { Button, Notice, StackBar, StatStrip, Text } from '@omniviewdev/kit';
import { Component, type ErrorInfo, type ReactNode } from 'react';
import type { ListSummaryV1 } from '@omniviewdev/runtime/ui/pages/v1';
import styles from './ListSummary.module.css';
import type { SummaryCoverage } from './summaryCoverage';

/** Thousands are grouped with a comma, as the footer's count groups them. */
const NUMBER = new Intl.NumberFormat('en-US');

type ListSummaryProps = {
  readonly summary: ListSummaryV1;
  /** The list's title: the name of its values. */
  readonly title: string;
  /** The words of the count, as the footer says them. */
  readonly nouns: { readonly one: string; readonly other: string };
  /** `loaded`: the set is not whole yet, and the summary says it is of the rows loaded so far. */
  readonly coverage: Exclude<SummaryCoverage, 'hidden'>;
  /** How many rows the source holds: what the rows loaded so far are. */
  readonly loaded: number;
};

/** A member that is there to draw: absent and empty are not, and one that is not a list is (the kit then throws, and the boundary says the summary failed to display). */
function drawn<T>(list: readonly T[] | undefined): list is readonly T[] {
  return list !== undefined && (!Array.isArray(list) || list.length > 0);
}

/** The values with the kit's `StatStrip` and the bar with its key with the kit's `StackBar`, then, while the set is not whole, what they are of. */
function Figures({ summary, title, nouns, coverage, loaded }: ListSummaryProps) {
  const { stats, columns, bar } = summary;
  return (
    <div className={styles.root} data-list-part="summary">
      {drawn(stats) ? <StatStrip label={`${title} summary`} items={stats} columns={columns} /> : null}
      {bar !== undefined && drawn(bar.parts) ? <StackBar label={bar.label} parts={bar.parts} max={bar.max} legend={bar.legend ?? 'row'} /> : null}
      {coverage === 'loaded' ? (
        <Text variant="caption" tone="muted" data-list-part="summary-coverage">
          {`Of the ${NUMBER.format(loaded)} ${loaded === 1 ? nouns.one : nouns.other} loaded so far`}
        </Text>
      ) : null}
    </div>
  );
}

type BoundaryState = {
  readonly error: Error | undefined;
  /** The summary `error` is about: when the hook answers another, the boundary tries it. */
  readonly summary: ListSummaryV1;
};

/**
 * The summary's error boundary: it is the plugin's data, and what it does while it draws is the summary's failure, said in its own place with a Retry, and the header, the toolbar, the rows and the footer stay. The error goes to the log,
 * never to the page, because its words are the plugin's. A summary the hook answers anew is tried again by itself, as a section of the Overview is (`SectionBoundary`).
 */
class SummaryBoundary extends Component<{ readonly summary: ListSummaryV1; readonly title: string; readonly children: ReactNode }, BoundaryState> {
  static getDerivedStateFromError(error: unknown): Partial<BoundaryState> {
    return { error: error instanceof Error ? error : new Error(String(error)) };
  }

  static getDerivedStateFromProps(props: { readonly summary: ListSummaryV1 }, state: BoundaryState): Partial<BoundaryState> | null {
    return props.summary === state.summary ? null : { summary: props.summary, error: undefined };
  }

  state: BoundaryState = { error: undefined, summary: this.props.summary };

  componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error(`[page] ${this.props.title}: its summary failed to render`, error, info.componentStack);
  }

  retry = (): void => {
    this.setState({ error: undefined });
  };

  render(): ReactNode {
    if (this.state.error === undefined) {
      return this.props.children;
    }

    return (
      <div className={styles.root} data-list-part="summary">
        <Notice
          tone="error"
          live="alert"
          title="The summary failed to display."
          actions={
            <Button variant="secondary" size="compact" onClick={this.retry}>
              Retry
            </Button>
          }
        />
      </div>
    );
  }
}

/**
 * The figures of a list (pages-summary), between its page header and its toolbar: what the hook says its rows add up to, as the kit's stat strip and stack bar, and under them, while the set is not whole, "Of the N <nouns> loaded so far".
 * The page decides whether it is drawn at all (`summaryCoverage.ts`); this draws it, in a boundary of its own.
 */
export function ListSummary(props: ListSummaryProps) {
  return (
    <SummaryBoundary summary={props.summary} title={props.title}>
      <Figures {...props} />
    </SummaryBoundary>
  );
}
