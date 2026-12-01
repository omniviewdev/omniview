import { useCallback, useContext, useId, useSyncExternalStore } from 'react';
import { ExtensionAuthorityContext } from '../../plugins/host/extensionAuthorityContext';
import { actionWord, factsLine, KIND_WORD, PLACEMENT_WORD } from '../../plugins/host/extensionWords';
import styles from './ExtensionsCard.module.css';

// What a plugin does with extension points, on its page of the Plugins page (EX5b; decision A28: the permission is the install, so the person can see what installing adds): the places it lets other plugins add to, and what it adds to other plugins' places, with the facts and the read
// each uses and the condition that decides where it shows. It is read from the static manifest the window already decoded (`authority.extensions`), so it is there without a line of the plugin running. The page installs nothing and asks nothing: this is information, and the install is
// the person's choice. Where the window cannot read the manifest it says why in the card's place (the manifest was refused, or the plugin is not running); nothing is drawn for a plugin that has no extension manifest, and none where the window has no extension authority.

const NEVER = (): (() => void) => () => undefined;

const list = (items: readonly string[]): string => items.join(', ');

export function ExtensionsCard({ id }: { readonly id: string }) {
  const authority = useContext(ExtensionAuthorityContext);
  const subscribe = useCallback((listener: () => void) => authority?.subscribeCatalogue(listener) ?? NEVER(), [authority]);
  const extensions = useSyncExternalStore(subscribe, () => authority?.extensions(id));
  const absence = useSyncExternalStore(subscribe, () => authority?.absence(id));
  const heading = useId();
  if (extensions === undefined ? absence === undefined : extensions.points.length === 0 && extensions.offers.length === 0) {
    return null;
  }

  return (
    <section className={styles.card} aria-labelledby={heading} data-pl-part="extensions">
      <h3 id={heading} className={styles.title}>
        Extensions
      </h3>
      {extensions === undefined ? <p className={styles.detail} data-pl-part="extensions-absent" data-ov-selectable>{absence}</p> : null}
      {extensions === undefined || extensions.points.length === 0 ? null : (
        <div className={styles.group} data-pl-part="extensions-declares">
          <h4 className={styles.heading}>Lets other plugins add</h4>
          <ul className={styles.list}>
            {extensions.points.map((point) => (
              <li key={point.point} className={styles.item}>
                <span className={styles.name}>{point.label}</span>
                <span className={styles.detail} data-ov-selectable>{`${PLACEMENT_WORD[point.placement]} · ${point.point}`}</span>
                <span className={styles.detail} data-ov-selectable>{factsLine(point.fields, point.read)}</span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {extensions === undefined || extensions.offers.length === 0 ? null : (
        <div className={styles.group} data-pl-part="extensions-adds">
          <h4 className={styles.heading}>Adds</h4>
          <ul className={styles.list}>
            {extensions.offers.map((offer) => (
              <li key={offer.key} className={styles.item}>
                <span className={styles.name}>{`${offer.label} → ${offer.ownerName} › ${offer.pointLabel}`}</span>
                <span className={styles.detail} data-ov-selectable>
                  {[
                    `${KIND_WORD[offer.kind]}${offer.action === undefined ? '' : ` that ${actionWord(offer.action)}`}`,
                    offer.requests.length === 0 ? undefined : `reads ${list(offer.requests)}`,
                    offer.read ? `uses ${offer.readId ?? 'the read the point declares'}` : undefined,
                    offer.when === '' ? undefined : `only when ${offer.when}`,
                  ].filter((part) => part !== undefined).join(' · ')}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  );
}
