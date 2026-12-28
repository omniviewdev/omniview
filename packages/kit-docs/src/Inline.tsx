import { Fragment } from 'react';

/** Text from JSDoc, where a `backtick` pair marks code. */
export function Inline({ text }: { text: string }) {
  return text
    .split(/`([^`]+)`/)
    .map((part, index) =>
      index % 2 === 1 ? <code key={index}>{part}</code> : <Fragment key={index}>{part}</Fragment>,
    );
}
