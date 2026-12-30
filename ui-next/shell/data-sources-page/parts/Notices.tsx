import { Button, Notice } from '@omniviewdev/kit';
import type { Page } from '../page';
import { ProblemPanel } from './ProblemPanel';

/** A plugin that does not run cannot say whether it keeps any source. */
export function notRunning(
  page: Page,
): { readonly title: string; readonly hint: string } | undefined {
  const { idle } = page.snapshot;
  return idle.length === 0
    ? undefined
    : {
        title: `${idle.map(({ name }) => name).join(' and ')} ${idle.length === 1 ? 'is' : 'are'} not running`,
        hint: `Any sources ${idle.length === 1 ? 'it keeps come back when it runs' : 'they keep come back when they run'}.`,
      };
}

/** What the page could not read of the host, above the sources in either layout. `late`: the host has had long enough, and some are not read. */
export function Notices({ page, late }: { readonly page: Page; readonly late: boolean }) {
  const kept = [...page.snapshot.kept.values()];
  const dropped = kept.reduce((count, each) => count + each.droppedValues, 0);
  const unread = kept.find((each) => each.unread !== undefined);
  const off = notRunning(page);
  return (
    <>
      {late && kept.some((each) => each.kind === 'loading') ? (
        <ProblemPanel
          tone="warning"
          title="Some sources are not read yet"
          actions={<Button onClick={page.reload}>Try again</Button>}
        >
          A plugin has not answered.
        </ProblemPanel>
      ) : null}
      {off === undefined || page.sources.length === 0 ? null : (
        <ProblemPanel
          tone="warning"
          title={off.title}
          actions={
            page.openPlugins === undefined ? undefined : (
              <Button onClick={page.openPlugins}>Open Plugins</Button>
            )
          }
        >
          {off.hint}
        </ProblemPanel>
      )}
      {unread === undefined ? null : (
        <ProblemPanel
          name={`${unread.keeper.provider.name} \u00b7 ${unread.keeper.name}`}
          title="could not be read"
          actions={
            <Button disabledReason={page.busy ? 'Working' : undefined} onClick={page.reload}>
              Try again
            </Button>
          }
        >
          {unread.unread}
        </ProblemPanel>
      )}
      {dropped === 0 ? null : (
        <Notice tone="warning">{`${String(dropped)} values were left out for reading as secrets.`}</Notice>
      )}
    </>
  );
}
