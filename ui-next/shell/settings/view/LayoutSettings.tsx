import { Button, ConfirmDialog, Stack } from '@omniviewdev/kit';
import { useState } from 'react';
import { createHostDocument, runtimeHostDocumentClient, type HostDocument } from '../hostDocument';
import { LAYOUT_DOCUMENT, resetLayout } from '../layoutReset';

// The Layout page of Settings: what a person arranged in the window (the columns of every list, the tabs and sections of the detail pages, the order of the bars' items) is one document, and this page has the one command that
// takes all of it back, behind a confirmation. The page carries no sentence: the arrangements are made where the things are, and this is only the way back.

/** The page's command and its confirmation. `document` is the host's layout document; Settings reaches the host's own when it is not given one. */
export function LayoutSettings({ document }: { readonly document?: HostDocument | undefined }) {
  const [own] = useState(() => createHostDocument(runtimeHostDocumentClient(), LAYOUT_DOCUMENT));
  const held = document ?? own;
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
      <div>
        <Button onClick={() => {
          setProblem(undefined);
          setAsking(true);
        }}>Reset all</Button>
      </div>
      {asking ? (
        <ConfirmDialog title="Reset all layouts?" message="Columns, tabs and sections go back to their defaults." confirmLabel="Reset" tone="danger" busy={pending} phase={pending ? 'pending' : undefined}
          error={problem} onCancel={() => {
            setAsking(false);
          }} onConfirm={() => {
            void reset();
          }} />
      ) : null}
    </Stack>
  );
}
