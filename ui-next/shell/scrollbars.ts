/** On the root while the system draws its scrollbars over the content (`over`), and on the box that tells it (`sensor`): `global.css`. */
const ATTRIBUTE = 'data-ov-scrollbars';

/**
 * Says on the root whether the scrollbars of this Mac are drawn over the content, before the first paint and whenever it changes: a mouse that is connected, or the choice in the system's settings, makes them stand always. Elsewhere the bar is
 * the app's own. Answers the stop.
 */
export function followScrollbars(document: Document): () => void {
  const view = document.defaultView;
  // Only WebKit on a Mac knows the system's text styles.
  if (view?.CSS?.supports?.('font', '-apple-system-body') !== true) {
    return () => undefined;
  }

  const root = document.documentElement;
  const sensor = document.createElement('div');
  sensor.setAttribute(ATTRIBUTE, 'sensor');
  sensor.setAttribute('aria-hidden', 'true');
  // As wide as what the bar leaves: its size changes with the kind of the bar.
  const inside = sensor.appendChild(document.createElement('div'));
  root.append(sensor);
  const read = () => {
    if (sensor.offsetWidth === sensor.clientWidth) {
      root.setAttribute(ATTRIBUTE, 'over');
    } else {
      root.removeAttribute(ATTRIBUTE);
    }
  };
  read();
  const observer = new view.ResizeObserver(read);
  observer.observe(inside);
  return () => {
    observer.disconnect();
    sensor.remove();
    root.removeAttribute(ATTRIBUTE);
  };
}
