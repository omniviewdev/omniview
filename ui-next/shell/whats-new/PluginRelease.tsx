import { SectionCard, Text } from '@omniviewdev/kit';
import type { Change, Release } from './core/types';
import { byArea, forPerson, newsOf, upkeepOf } from './core/view';
import { ChangeRows, iconOf, KindBar, MaintenanceCard, NothingVisible, Prose } from './parts';
import { platformHere } from './words';
import styles from './whatsNew.module.css';

/** Up to here a release is one list: a card for each area would be more frame than words. */
const SHORT = 6;

/** What a release of a plugin tells the person on this computer. `undefined` where it has changes and none is for them: that is no release without changes, and its Markdown says whom it is for. */
export function toldHere(release: Release): readonly Change[] | undefined {
  // The update server has the pictures of Omniview's own releases, and nobody has a plugin's yet.
  const changes = forPerson(newsOf(release), platformHere()).map(
    ({ media: _media, alt: _alt, ...change }): Change => change,
  );
  return changes.length === 0 && release.changes.length > 0 ? undefined : changes;
}

/** One release of a plugin, as a list of its own under the heading of its version. */
export function PluginRelease({
  release,
  changes,
}: {
  readonly release: Release;
  readonly changes: readonly Change[];
}) {
  const { headline, summary = '', why, areas } = release;
  const upkeep = (
    <MaintenanceCard level={4} upkeep={upkeepOf([release])} why={why === undefined ? [] : [why]} />
  );
  const groups = byArea(changes);
  return (
    <div className={styles.release} data-ov-selectable="">
      {headline === undefined ? null : <Text as="p">{headline}</Text>}
      <Prose text={summary} />
      {changes.length > 0 ? (
        <>
          <KindBar changes={changes} />
          {changes.length <= SHORT || groups.length === 1 ? (
            <SectionCard title="Changes" level={4} count={changes.length}>
              <ChangeRows under={4} changes={changes} />
            </SectionCard>
          ) : (
            groups.map(([id, inside]) => (
              <SectionCard
                key={id}
                title={areas[id]?.label ?? id}
                level={4}
                count={inside.length}
                mark={{ icon: iconOf(areas[id]?.icon) }}
              >
                <ChangeRows under={4} changes={inside} />
              </SectionCard>
            ))
          )}
          {upkeep}
        </>
      ) : summary === '' ? (
        <NothingVisible>{upkeep}</NothingVisible>
      ) : (
        upkeep
      )}
    </div>
  );
}
