import type { ReactNode } from 'react';
import styles from './WindowFrame.module.css';

export type WindowFrameProps = {
  readonly title: string;
  /** The system draws the window's buttons in the caption, as in the main window: the caption keeps their room. */
  readonly nativeControls: boolean;
  /** What stands at the end of the caption: Close, where the system draws no buttons. */
  readonly end?: ReactNode;
  /** What the window has to tell, under its caption. */
  readonly notice?: ReactNode;
  /** False while the host has the window hidden: nothing is laid out or painted. */
  readonly visible?: boolean | undefined;
  readonly part: string;
  readonly children: ReactNode;
};

/** A window beside the main one, such as Settings: one ground from edge to edge, a caption that moves it and says its title, and its content under that, which paints its own sheets. */
export function WindowFrame({
  title,
  nativeControls,
  end,
  notice,
  visible = true,
  part,
  children,
}: WindowFrameProps) {
  return (
    <div
      className={styles.window}
      data-ov-area="window"
      data-visible={visible}
      data-window-part={part}
    >
      <div>
        <header
          className={styles.caption}
          data-native-controls={nativeControls ? '' : undefined}
          data-window-part="caption"
        >
          <h1 className={styles.title}>{title}</h1>
          {end}
        </header>
        {notice}
      </div>
      <div className={styles.body}>{children}</div>
    </div>
  );
}
