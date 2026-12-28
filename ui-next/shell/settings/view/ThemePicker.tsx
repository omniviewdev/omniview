import { Icon, Text, useCatalogThemes, useField, type ThemeCatalogTheme } from '@omniviewdev/kit';
import {
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import styles from './ThemePicker.module.css';

type ThemePickerProps = {
  readonly label: string;
  readonly value: string;
  readonly scheme?: ThemeCatalogTheme['scheme'] | undefined;
  readonly onChoose: (id: string) => void;
};

type Family = { readonly label: string; readonly variants: ThemeCatalogTheme[] };

function groupThemes(themes: readonly ThemeCatalogTheme[], scheme: ThemePickerProps['scheme']) {
  const builtIn: ThemeCatalogTheme[] = [];
  const installed = new Map<string, Family>();
  const yours = new Map<string, Family>();
  for (const theme of themes) {
    if (scheme !== undefined && scheme !== theme.scheme) {
      continue;
    }

    if (theme.family === undefined) {
      builtIn.push(theme);
      continue;
    }

    const section = theme.ownerKind === 'user' ? yours : installed;
    const key = `${theme.owner ?? ''}/${theme.family.id}`;
    const row = section.get(key);
    if (row === undefined) {
      section.set(key, { label: theme.family.name, variants: [theme] });
    } else {
      row.variants.push(theme);
    }
  }

  return { builtIn, installed, yours };
}

function PickerGroup({
  label,
  children,
}: {
  readonly label: string;
  readonly children: ReactNode;
}) {
  const labelId = useId();
  return (
    <div className={styles.group} role="group" aria-labelledby={labelId}>
      <div id={labelId}>
        <Text variant="title">{label}</Text>
      </div>
      {children}
    </div>
  );
}

/** Keep the saved choice visible even when the catalog cannot render it. */
export function ThemePicker({ label, value, scheme, onChoose }: ThemePickerProps) {
  const field = useField();
  const name = useId();
  const themes = useCatalogThemes();
  const { builtIn, installed, yours } = useMemo(
    () => groupThemes(themes, scheme),
    [themes, scheme],
  );
  const selected = themes.find(
    (theme) => theme.id === value && (scheme === undefined || theme.scheme === scheme),
  );
  const stop = selected?.id ?? builtIn[0]?.id;
  const locked = field?.disabledReason !== undefined || field?.readOnly === true;
  const unavailable = value !== '' && selected === undefined;
  const reasonId = field?.disabledReason && !field.reasonShown ? `${name}-reason` : undefined;
  const unavailableId = unavailable ? `${name}-unavailable` : undefined;
  const describedBy =
    [field?.describedBy, reasonId, unavailableId].filter(Boolean).join(' ') || undefined;
  const picker = useRef<HTMLDivElement>(null);
  const focusedChoiceRemoved = useRef(false);
  const trackChoice = useCallback((radio: HTMLInputElement | null) => {
    if (!radio) {
      return;
    }

    return () => {
      if (radio.ownerDocument.activeElement === radio) {
        focusedChoiceRemoved.current = true;
      }
    };
  }, []);
  useLayoutEffect(() => {
    const group = picker.current;
    if (!focusedChoiceRemoved.current || !group) {
      return;
    }

    focusedChoiceRemoved.current = false;
    // Catalog updates can remove a focused radio without selecting another choice.
    if (group.ownerDocument.activeElement === group.ownerDocument.body) {
      group.querySelector<HTMLInputElement>('input[type="radio"][tabindex="0"]:enabled')?.focus();
    }
  }, [themes, scheme]);

  // Native radio groups already handle arrows, Space and wrapping. Add the end keys used by the other choice controls.
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (
      locked ||
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      (event.key !== 'Home' && event.key !== 'End')
    ) {
      return;
    }

    event.preventDefault();
    const radios = event.currentTarget.querySelectorAll<HTMLInputElement>(
      'input[type="radio"]:enabled',
    );
    const radio = radios.item(event.key === 'Home' ? 0 : radios.length - 1);
    radio?.focus();
    radio?.click();
  };

  const choice = (theme: ThemeCatalogTheme, kind: 'card' | 'variant') => {
    const checked = theme.id === value;
    const description = `${name}-${theme.id}-description`;
    const themeScheme = theme.scheme === 'dark' ? 'Dark' : 'Light';
    const notice = theme.missingParent
      ? `Base theme unavailable. Using ${theme.scheme === 'dark' ? 'Void' : 'Light'} until it returns.`
      : undefined;
    const noticeId = notice && `${description}-notice`;
    return (
      <label key={theme.id} className={`${styles.choice} ${styles[kind]}`}>
        <input
          ref={trackChoice}
          className={styles.radio}
          type="radio"
          name={name}
          id={theme.id === stop ? field?.controlId : undefined}
          value={theme.id}
          aria-label={theme.name}
          aria-describedby={noticeId ? `${description} ${noticeId}` : description}
          checked={checked}
          tabIndex={theme.id === stop ? 0 : -1}
          disabled={locked}
          onChange={() => {
            onChoose(theme.id);
          }}
        />
        <span className={styles.name}>
          <Text>{theme.name}</Text>
        </span>
        <span id={description} hidden>
          {theme.contrast === 'high' ? `High contrast, ${themeScheme.toLowerCase()}` : themeScheme}
        </span>
        <span className={styles.mark} aria-hidden="true">
          {checked ? <Icon name="check" /> : null}
        </span>
        <span className={styles.swatches} data-ov-theme={theme.id} aria-hidden="true">
          <span className={styles.window} />
          <span className={styles.editor} />
          <span className={styles.ink} />
          <span className={styles.accent} />
          <span className={styles.status} />
        </span>
        {notice ? (
          <span id={noticeId} className={styles.notice}>
            <Text variant="caption" tone="muted">
              {notice}
            </Text>
          </span>
        ) : null}
      </label>
    );
  };

  const families = (title: string, rows: ReadonlyMap<string, Family>) =>
    rows.size > 0 ? (
      <PickerGroup label={title}>
        {Array.from(rows, ([key, { label: family, variants }]) => (
          <div key={key} className={styles.family} role="group" aria-label={family}>
            <div>
              <Text>{family}</Text>
            </div>
            <div className={styles.variants}>
              {variants.map((theme) => choice(theme, 'variant'))}
            </div>
          </div>
        ))}
      </PickerGroup>
    ) : null;

  return (
    <div
      ref={picker}
      className={styles.picker}
      role="radiogroup"
      aria-label={field ? undefined : label}
      aria-labelledby={field?.labelId}
      aria-describedby={describedBy}
      aria-invalid={field?.invalid ? true : undefined}
      aria-disabled={field?.disabledReason ? true : undefined}
      aria-readonly={field?.readOnly ? true : undefined}
      aria-required={field?.required ? true : undefined}
      tabIndex={locked ? 0 : undefined}
      onKeyDown={onKeyDown}
    >
      <PickerGroup label="Built in">
        <div className={styles.cards}>{builtIn.map((theme) => choice(theme, 'card'))}</div>
      </PickerGroup>
      {families('Installed', installed)}
      {families('Yours', yours)}
      {unavailable ? (
        <label className={styles.unavailable}>
          <input type="radio" name={name} value={value} checked disabled />
          <span id={unavailableId}>
            <Text variant="caption" tone="muted">
              Unavailable: {value}
            </Text>
          </span>
        </label>
      ) : null}
      {reasonId ? (
        <span id={reasonId} hidden>
          {field?.disabledReason}
        </span>
      ) : null}
    </div>
  );
}
