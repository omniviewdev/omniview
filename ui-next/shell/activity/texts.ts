import { OPERATIONS_TOOL_ID } from '../panel/operations/tool';

type Shown<T> = {
  readonly getSnapshot: () => T;
  readonly subscribe: (listener: () => void) => () => void;
};

/** Asks for the texts of messages that are missing when a person opens a list of messages: the bell, or the tool. */
export function readTextsOnOpen(
  bell: Shown<{ readonly open: boolean }> | undefined,
  panel: Shown<{ readonly open: boolean; readonly tool: string | null }>,
  read: () => void,
): () => void {
  const watch = <T>(list: Shown<T>, shows: (state: T) => boolean) => {
    const isShown = () => shows(list.getSnapshot());
    let was = isShown();
    return list.subscribe(() => {
      const is = isShown();
      if (is && !was) {
        read();
      }

      was = is;
    });
  };

  const stops = [
    ...(bell === undefined ? [] : [watch(bell, ({ open }) => open)]),
    watch(panel, ({ open, tool }) => open && tool === OPERATIONS_TOOL_ID),
  ];
  return () => {
    stops.forEach((stop) => {
      stop();
    });
  };
}
