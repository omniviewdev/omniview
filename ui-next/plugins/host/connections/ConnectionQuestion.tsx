import { Checkbox, Stack, Status, Text } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { Questions } from '../../../shell/connections/contracts';
import { Question } from '../../../shell/Question';

// The dialog of the question a verb on a connection asks (KL4; `questions.ts`): the kit's `ConfirmDialog`, drawn by the host over the window, nothing while no question is open. Mounting is opening: the question is the
// store's, so a dialog that is shown for another question starts clean (`key`), and the person's answer goes back to the store, which settles the verb the plugin called. A question with an option (a removal that may clear the history of
// the connection too) draws it as a checkbox, checked until the person unchecks it, with what it does under it: the destructive choice and its warning are in the dialog, at the moment of the choice.

export function ConnectionQuestion({ questions }: { readonly questions: Questions }) {
  const open = useSyncExternalStore(questions.subscribe, questions.getSnapshot);
  return open === null ? null : (
    <Question
      of={open.of}
      key={open.id}
      title={open.title}
      icon={open.icon}
      tone={open.tone}
      subject={open.subject}
      message={open.message}
      confirmLabel={open.confirmLabel}
      details={
        open.option === undefined && open.unsaved === undefined ? undefined : (
          <Stack gap={8}>
            {open.unsaved === undefined ? null : <Status role="attention" motion="still">{`${String(open.unsaved)} with unsaved changes`}</Status>}
            {open.option === undefined ? null : (
              <>
                <Checkbox label={open.option.label} checked={open.checked} readOnly={open.busy} onCheckedChange={questions.setChecked} />
                <Text as="p" tone="muted">
                  {open.option.detail}
                </Text>
              </>
            )}
          </Stack>
        )
      }
      busy={open.busy}
      error={open.error}
      onConfirm={questions.confirm}
      onCancel={questions.cancel}
    />
  );
}
