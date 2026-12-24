import { LayoutSwitch } from '@omniviewdev/kit';
import { useState } from 'react';
import styles from './LayoutSwitch.examples.module.css';

const LAYOUTS = [
  { value: 'cards', label: 'Cards', icon: 'layout-grid', hint: 'Each item as a card.' },
  { value: 'workbench', label: 'Workbench', icon: 'panel-left', hint: 'A list beside the item that is open.' },
] as const;

function Held() {
  const [layout, setLayout] = useState<'cards' | 'workbench'>('cards');
  return <LayoutSwitch page="Items" layouts={LAYOUTS} value={layout} onValueChange={setLayout} />;
}

/** A page of 620 px or more: a glyph and a word for each layout. */
export const Wide = () => (
  <div className={styles.wide}>
    <Held />
  </div>
);

/** A narrower page: the glyphs alone, with the same names for a screen reader and as tips. */
export const Narrow = () => (
  <div className={styles.narrow}>
    <Held />
  </div>
);
