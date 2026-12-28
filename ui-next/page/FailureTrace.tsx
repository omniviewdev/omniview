import { Button, Stack, Text } from '@omniviewdev/kit';
import { useState } from 'react';

/** Page contributions also supply these values directly, outside the binding mapper. */
export function FailureTrace({
  traceId,
  message,
}: {
  readonly traceId: string;
  readonly message?: string | undefined;
}) {
  const [feedback, setFeedback] = useState('');
  if (
    typeof traceId !== 'string' ||
    !/^[0-9a-f]{32}$/.test(traceId) ||
    traceId === '00000000000000000000000000000000'
  ) {
    return null;
  }

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(traceId);
      setFeedback('Trace ID copied.');
    } catch {
      setFeedback('Could not copy. Select the trace ID and copy it manually.');
    }
  };

  return (
    <Stack gap={4}>
      {message ? <Text>{message}</Text> : null}
      <Stack direction="row" gap={8} align="center">
        <Text variant="caption" tone="muted">
          Trace ID
        </Text>
        <code data-ov-selectable="">{traceId}</code>
        <Button
          variant="ghost"
          size="compact"
          icon="copy"
          onClick={() => {
            void copy();
          }}
        >
          Copy trace ID
        </Button>
        <span role="status">{feedback}</span>
      </Stack>
    </Stack>
  );
}
