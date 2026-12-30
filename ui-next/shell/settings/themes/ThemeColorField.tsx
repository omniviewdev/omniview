import { Button, Field, TextInput } from '@omniviewdev/kit';
import { useEffect, useRef, useState } from 'react';
import styles from './CustomizeThemes.module.css';

type ScreenPicker = new () => {
  open(options: { readonly signal: AbortSignal }): Promise<{ readonly sRGBHex: string }>;
};

export const hexHelp = 'Use #RRGGBB or #RRGGBBAA.';

export function ThemeColorField({
  label,
  value,
  resolved,
  invalid,
  disabledReason,
  onChange,
  onRevert,
}: {
  readonly label: string;
  readonly value: string;
  readonly resolved: string;
  readonly invalid: boolean;
  readonly disabledReason?: string | undefined;
  readonly onChange: (value: string) => void;
  readonly onRevert?: (() => void) | undefined;
}) {
  const EyeDropper = (window as Window & { EyeDropper?: ScreenPicker }).EyeDropper;
  const request = useRef<AbortController | undefined>(undefined);
  const [picking, setPicking] = useState(false);
  const [failed, setFailed] = useState(false);
  useEffect(() => () => request.current?.abort(), []);

  const sample = async () => {
    if (!EyeDropper || request.current) {
      return;
    }

    const controller = new AbortController();
    request.current = controller;
    setPicking(true);
    setFailed(false);
    try {
      const { sRGBHex } = await new EyeDropper().open({ signal: controller.signal });
      if (!controller.signal.aborted) {
        onChange(sRGBHex + resolved.slice(7));
      }
    } catch (error) {
      if (
        !controller.signal.aborted &&
        (!(error instanceof DOMException) || error.name !== 'AbortError')
      ) {
        setFailed(true);
      }
    } finally {
      if (!controller.signal.aborted) {
        request.current = undefined;
        setPicking(false);
      }
    }
  };

  const message = invalid ? ({ kind: 'error', text: hexHelp } as const) : undefined;
  return (
    <div className={styles.colorField}>
      <Field label={label} layout="stacked" message={message} disabledReason={disabledReason}>
        <TextInput
          value={value}
          onValueChange={onChange}
          maxLength={9}
          mono
          dirty={invalid && onRevert !== undefined}
          onRevert={onRevert}
        />
      </Field>
      <div className={styles.colorTools}>
        <input
          type="color"
          tabIndex={0}
          className={styles.nativeColor}
          aria-label={`Choose ${label.toLowerCase()}`}
          aria-disabled={disabledReason ? 'true' : undefined}
          value={resolved.slice(0, 7)}
          onClick={(event) => {
            if (disabledReason) {
              event.preventDefault();
            }
          }}
          onChange={(event) => {
            if (!disabledReason) {
              onChange(event.currentTarget.value + resolved.slice(7));
            }
          }}
        />
        {EyeDropper ? (
          <Button
            size="row"
            variant="ghost"
            onClick={sample}
            busy={picking}
            disabledReason={disabledReason}
          >
            Pick from screen
          </Button>
        ) : null}
      </div>
      {failed ? (
        <p className={styles.error} role="alert">
          Couldn’t pick a color from the screen.
        </p>
      ) : null}
    </div>
  );
}
