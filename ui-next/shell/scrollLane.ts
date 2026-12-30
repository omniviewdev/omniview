import styles from './scrollLane.module.css';

let room: number | undefined;

/**
 * What a scroll bar of the system takes from what it stands in, in pixels: 0 where the system draws it over the content, and where the bar is the app's own (`global.css`). It is read once, for a size that has to be the
 * same whether a list scrolls or not.
 */
export function systemLane(): number {
  if (room === undefined) {
    room = 0;
    if (typeof CSS !== 'undefined' && CSS.supports?.('font', '-apple-system-body')) {
      const box = document.createElement('div');
      box.className = styles.box;
      document.body.append(box);
      room = box.offsetWidth - box.clientWidth;
      box.remove();
    }
  }

  return room;
}
