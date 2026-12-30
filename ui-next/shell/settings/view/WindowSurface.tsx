import { IconButton, Notice } from '@omniviewdev/kit';
import { useContext, useState } from 'react';
import { TEXT_SIZE_UNSAVED, TextSizeFailures } from '../../../textSizeFailures';
import { SettingsWindowShown } from '../context';
import { platformOf } from '../../core/chords';
import type { PageMemory } from '../host';
import type { SettingsSession } from '../model/session';
import { useSettingsWindowChord } from '../useSettingsChords';
import { WindowFrame } from '../../window/WindowFrame';
import { Body } from './Body';

export type WindowSurfaceProps = {
  readonly session: SettingsSession;
  readonly page: PageMemory;
  /** Hides the window: Close, Escape and the close chord. The window is kept, not destroyed (`HideSettings`). */
  readonly onClose: () => void;
  /** Counts up each time the host asks for a page: the body goes to the page the memory names. */
  readonly request: number;
  /** False while the host has the window hidden: nothing is laid out or painted. */
  readonly visible: boolean;
};

/**
 * Settings as the content of its own window, the original application's: no shell around it (no rail, tabs or panel), a 41 px caption that moves the window and holds the title and Close, and the one `Body` under it. On a Mac the system draws the buttons of
 * the window in the caption; elsewhere the window is frameless, so Close is drawn here. Escape and the close chord (Cmd+W, Ctrl+W) do the same, and a key that something in the page has
 * already used (an open picker, a field) is not taken from it. Closing hides the window and keeps this page (its drafts too, as the original did).
 */
export function WindowSurface({ session, page, onClose, request, visible }: WindowSurfaceProps) {
  useSettingsWindowChord(onClose, visible);
  const unsavedTextSize = useContext(TextSizeFailures);
  const [mac] = useState(() => platformOf(navigator) === 'mac');

  return (
    <WindowFrame
      title="Settings"
      part="settings"
      nativeControls={mac}
      visible={visible}
      end={
        mac ? undefined : (
          <IconButton icon="close" label="Close" variant="ghost" size="row" onClick={onClose} />
        )
      }
      notice={
        unsavedTextSize === 0 ? undefined : (
          <Notice tone="warning" title={TEXT_SIZE_UNSAVED} live="alert" />
        )
      }
    >
      <SettingsWindowShown value={visible}>
        <Body request={request} session={session} page={page} headingLevel="h2" />
      </SettingsWindowShown>
    </WindowFrame>
  );
}
