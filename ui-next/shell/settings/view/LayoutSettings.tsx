import { Button, GroupHeader, SegmentedControl, SettingsRow, Stack } from '@omniviewdev/kit';
import { useEffect, useState, useSyncExternalStore } from 'react';
import { createColumnLayouts, type PageLayoutStore } from '../../../page/columnLayout';
import {
  layoutOn,
  PAGES_WITH_LAYOUTS,
  type PageWithLayouts,
} from '../../../page/columnLayout/pageLayouts';
import { browserLifecycle } from '../../session';
import { createHostDocument, runtimeHostDocumentClient, type HostDocument } from '../hostDocument';
import { LAYOUT_DOCUMENT, resetLayout } from '../layoutReset';
import { Question } from '../../Question';

// The Layout page of Settings: what a person arranged in the window (the columns of every list, the tabs and sections of the detail pages, the order of the bars' items, the layout of each page that has a choice) is one document. The page has
// one row for each page with layouts, and the one command that takes all of it back, behind a confirmation. It carries no sentence: the arrangements are made where the things are, and this is only the way back.

function PageRow({
  page,
  store,
  divider,
}: {
  readonly divider: boolean;
  readonly page: PageWithLayouts;
  readonly store: PageLayoutStore;
}) {
  const { layout, writable } = useSyncExternalStore(store.subscribe, () =>
    store.snapshot(page.page),
  );
  const unreadable = useSyncExternalStore(store.subscribe, store.unreadable);
  // The first read is out: none is chosen, and none can be, because the store would drop the choice.
  const reading = !writable && !unreadable;
  return (
    <SettingsRow
      label={page.title}
      divider={divider}
      modified={layout !== undefined && layout !== page.layouts[0].id}
      onReset={() => {
        store.write(page.page, undefined);
      }}
      resetLabel={`Reset ${page.title} layout`}
      disabledReason={unreadable ? 'The layout could not be read.' : undefined}
    >
      <SegmentedControl
        label={page.title}
        options={page.layouts.map(({ id, label, icon }) => ({
          value: id,
          label,
          icon,
          disabledReason: reading ? 'The layout is being read.' : undefined,
        }))}
        value={reading ? '' : layoutOn(page, layout)}
        onValueChange={(next) => {
          store.write(page.page, next);
        }}
      />
    </SettingsRow>
  );
}

/** The page's rows, its command and the command's confirmation. `document` is the host's layout document; Settings reaches the host's own when it is not given one. */
export function LayoutSettings({
  document,
  level = 'h3',
}: {
  readonly document?: HostDocument | undefined;
  readonly level?: 'h3' | 'h4' | undefined;
}) {
  const [held] = useState(
    () => document ?? createHostDocument(runtimeHostDocumentClient(), LAYOUT_DOCUMENT),
  );
  const [layouts] = useState(() =>
    createColumnLayouts({ backend: held, lifecycle: browserLifecycle() }),
  );
  useEffect(() => {
    layouts.activate();
    return layouts.dispose;
  }, [layouts]);
  const [asking, setAsking] = useState(false);
  const [pending, setPending] = useState(false);
  const [problem, setProblem] = useState<string>();

  const reset = async (): Promise<void> => {
    setPending(true);
    setProblem(undefined);
    try {
      await resetLayout(held);
      setAsking(false);
    } catch (error) {
      setProblem(error instanceof Error ? error.message : 'The layout could not be reset.');
    } finally {
      setPending(false);
    }
  };

  return (
    <Stack gap={12}>
      <GroupHeader title="Page Layouts" level={level === 'h3' ? 3 : 4}>
        {PAGES_WITH_LAYOUTS.map((page, index) => (
          <PageRow
            key={page.page}
            page={page}
            store={layouts.pages}
            divider={index < PAGES_WITH_LAYOUTS.length - 1}
          />
        ))}
      </GroupHeader>
      <div>
        <Button
          onClick={() => {
            setProblem(undefined);
            setAsking(true);
          }}
        >
          Reset all
        </Button>
      </div>
      {asking ? (
        <Question
          of="layouts"
          title="Reset all layouts?"
          message="Columns, tabs, sections and page layouts go back to their defaults."
          confirmLabel="Reset"
          tone="danger"
          busy={pending}
          phase={pending ? 'pending' : undefined}
          error={problem}
          onCancel={() => {
            setAsking(false);
          }}
          onConfirm={() => {
            void reset();
          }}
        />
      ) : null}
    </Stack>
  );
}
