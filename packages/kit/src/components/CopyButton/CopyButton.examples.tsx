import { CopyButton, Stack, Text } from '@omniviewdev/kit';

/** A copy glyph beside a value, named for what it copies. */
export const Default = () => (
  <Stack direction="row" gap={8} align="center">
    <Text>ns-1.example.net</Text>
    <CopyButton label="name server ns-1.example.net" text="ns-1.example.net" size="row" />
  </Stack>
);

/** With its words: "Copy record", then "Copied". */
export const Words = () => (
  <CopyButton
    label="record"
    text="www.example.net 300 IN A 192.0.2.1"
    face="words"
    variant="secondary"
  />
);
