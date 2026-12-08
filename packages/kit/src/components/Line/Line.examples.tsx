import { Chip, Icon, Line, Status, Text } from '@omniviewdev/kit';

/** A title and the muted fragment after it: 13 px semibold and 12 px words on one baseline. */
export const TitleAndFragment = () => (
  <Line gap={8}>
    <Text variant="title">Vault (broken)</Text>
    <Text variant="caption" tone="muted">
      0.1.0
    </Text>
  </Line>
);

/** A stage and how it stands: the stage's name and the word of its state share the baseline, and the state's glyph is centred on the line. */
export const StageAndState = () => (
  <Line gap={4}>
    <Text tone="muted">Build</Text>
    <Status role="error">Failed</Status>
  </Line>
);

/** A glyph, a name, the sentence after it and a chip: the glyph is centred, the words of every size share one baseline, and the 18 px chip stands out of the 16 px line evenly. */
export const GlyphNameAndChip = () => (
  <Line gap={8}>
    <Icon name="box" />
    <Text variant="title">Kubernetes</Text>
    <Text variant="caption" tone="muted">
      Did not start
    </Text>
    <Chip>Built-in</Chip>
  </Line>
);
