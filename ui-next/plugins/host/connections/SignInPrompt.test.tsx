import { act, render, screen } from '@testing-library/react';
import { expect, it } from 'vitest';
import { connection, connectionStore } from '../home/homeTesting';
import { labelled, labelOf } from '../../../shell/connections/labels';
import { createSignIns, type SignInNotice } from './signIn';
import { SignInPrompt } from './SignInPrompt';

const dialog = HTMLDialogElement.prototype as unknown as { showModal?: () => void };
dialog.showModal ??= function showModal(this: HTMLDialogElement) {
  this.setAttribute('open', '');
};

it('says which of two connections that are called the same signs in', () => {
  let tell: (notice: SignInNotice) => void = () => undefined;
  const signIns = createSignIns({
    onSignIn: (listener) => {
      tell = listener;
      return () => undefined;
    },
    openAddress: async () => undefined,
    cancelSignIn: async () => undefined,
  });
  const rows = labelled([connection('acme', 'k-1', 'prod'), connection('acme', 'k-2', 'prod')]);
  render(<SignInPrompt signIns={signIns} connections={connectionStore(rows)} />);
  act(() => {
    tell({
      kind: 'prompted',
      prompt: {
        id: 'a',
        plugin: 'acme',
        key: 'k-2',
        address: 'https://sign.in',
        code: 'AB-CD',
        codeInAddress: true,
        opened: true,
      },
    });
  });
  expect(screen.getByRole('dialog')).toHaveTextContent(labelOf(rows[1]));
});
