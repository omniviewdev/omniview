import { Text } from '@omniviewdev/kit';

/** The default: text of a window is not selectable (a drag across it selects nothing), like a label in a desktop app. */
export const NotSelectable = () => <Text>Region</Text>;

/** Content a person copies (an id, a path, an error): `selectable` lets it be selected, and its pointer is the text caret. */
export const Selectable = () => (
  <Text selectable variant="caption">
    registry.example.io/orders-api:1.8.2
  </Text>
);
