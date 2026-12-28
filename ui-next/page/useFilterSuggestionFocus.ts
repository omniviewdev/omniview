import {
  useLayoutEffect,
  useRef,
  type FocusEvent,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
} from 'react';

const SUGGESTION = 'data-ov-filter-suggestion';
const LITERAL = 'data-ov-filter-literal';
const NO_CONTROLS: readonly HTMLElement[] = [];

/** Move focus to actual suggestions without retaining them across a publication. */
export function useFilterSuggestionFocus(
  root: RefObject<HTMLDivElement | null>,
  list: RefObject<HTMLDivElement | null>,
  inputPart: string,
  pending: boolean,
) {
  const focused = useRef<
    { readonly control: HTMLElement; readonly value: string; readonly literal: boolean } | undefined
  >(undefined);
  const suppressLiteral = useRef(false);
  const searchInput = () =>
    root.current?.querySelector<HTMLInputElement>(`[data-ov-part="${inputPart}"]`);
  const suggestions = (includeLiterals: boolean) =>
    list.current?.querySelectorAll<HTMLElement>(
      includeLiterals ? `[${SUGGESTION}]` : `[${SUGGESTION}]:not([${LITERAL}])`,
    ) ?? NO_CONTROLS;
  const forget = () => {
    focused.current = undefined;
    suppressLiteral.current = false;
  };

  useLayoutEffect(() => {
    const previous = focused.current;
    if (previous === undefined) {
      return;
    }

    const { activeElement, body } = previous.control.ownerDocument;
    if (activeElement === previous.control) {
      return;
    }

    const input = searchInput();
    if (input == null || (activeElement !== input && activeElement !== body)) {
      forget();
      return;
    }

    // A focused literal may become an observed suggestion, but never replace a
    // disappeared observation with an unverified literal.
    for (const control of suggestions(previous.literal)) {
      if (control.getAttribute(SUGGESTION) === previous.value) {
        control.focus();
        return;
      }
    }

    input.focus({ preventScroll: true });
    // An Enter meant for a removed suggestion is not consent to apply the draft.
    suppressLiteral.current = true;
    focused.current = pending ? previous : undefined;
  });

  const onFocusCapture = (event: FocusEvent<HTMLDivElement>) => {
    forget();
    const { target } = event;
    if (target instanceof HTMLElement && list.current?.contains(target)) {
      const value = target.getAttribute(SUGGESTION);
      if (value !== null) {
        focused.current = { control: target, value, literal: target.hasAttribute(LITERAL) };
      }
    }
  };

  const onBlurCapture = (event: FocusEvent<HTMLDivElement>) => {
    const next = event.relatedTarget;
    if (
      next !== null &&
      next !== event.currentTarget.ownerDocument.body &&
      !event.currentTarget.contains(next)
    ) {
      forget();
    }
  };

  const onPointerDownCapture = (event: PointerEvent<HTMLDivElement>) => {
    if (event.target === searchInput()) {
      forget();
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (
      event.nativeEvent.isComposing ||
      event.nativeEvent.keyCode === 229 ||
      event.defaultPrevented ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      (event.key !== 'ArrowDown' && event.key !== 'ArrowUp' && event.key !== 'Enter')
    ) {
      return;
    }

    const { target, key } = event;
    const input = searchInput();
    const item =
      target instanceof HTMLElement &&
      list.current?.contains(target) &&
      target.hasAttribute(SUGGESTION)
        ? target
        : undefined;
    if (item === undefined && (target !== input || key === 'Enter')) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    if (key === 'Enter') {
      if (!event.repeat) {
        item?.click();
      }

      return;
    }

    const controls = suggestions(false);
    if (item === undefined) {
      if (controls.length === 0) {
        suppressLiteral.current = true;
      } else {
        controls[key === 'ArrowDown' ? 0 : controls.length - 1].focus();
      }

      return;
    }

    for (let index = 0; index < controls.length; index += 1) {
      if (controls[index] === item) {
        const next =
          key === 'ArrowDown' ? controls[index + 1] : index === 0 ? input : controls[index - 1];
        next?.focus();
        return;
      }
    }
  };

  return {
    searchInput,
    forget,
    onFocusCapture,
    onBlurCapture,
    onKeyDown,
    onPointerDownCapture,
    canSubmitLiteral: () => !suppressLiteral.current,
  };
}
