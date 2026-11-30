import { ConfirmDialog } from '@omniviewdev/kit';
import { useSyncExternalStore } from 'react';
import type { ExtensionAuthority } from './extensionAuthority';
import { commandsOf } from './extensionCommand';

// The dialog of the question a command asks before it runs (`extensionCommand.ts`): the kit's `ConfirmDialog`, drawn by the host over the window with the words the offer declared and the plugin it is from, nothing while no question is open. Mounting is opening: a
// contributor has no part in it, since no code of it has run, and cannot restyle it. A destructive command is drawn in the danger tone, with the focus on Cancel.

export function ExtensionCommandQuestion({ authority }: { readonly authority: ExtensionAuthority }) {
  const { question } = commandsOf(authority);
  const open = useSyncExternalStore(question.subscribe, question.getSnapshot);
  return open === null ? null : (
    <ConfirmDialog
      key={open.id}
      title={open.title}
      subject={open.subject}
      message={open.message}
      confirmLabel={open.verb}
      tone={open.destructive ? 'danger' : 'neutral'}
      onConfirm={question.confirm}
      onCancel={question.cancel}
    />
  );
}
