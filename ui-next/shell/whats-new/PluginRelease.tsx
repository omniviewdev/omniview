import { SectionCard, Text } from '@omniviewdev/kit';
import type { Change, Release } from './core/types';
import { byArea, forPerson, newsOf, upkeepOf } from './core/view';
import { ChangeRows, iconOf, KindBar, MaintenanceCard, NothingVisible, Prose } from './parts';
import { platformHere } from './words';
import styles from './whatsNew.module.css';

/** Up to here a release is one list: a card for each area would be more frame than words. */
const SHORT = 6;

/** What a release of a plugin tells the person on this computer. `undefined` where its Markdown says more: it has changes and none is for them, or it says nothing at all. */
export function toldHere(release: Release): readonly Change[] | undefined {
  // The update server has the pictures of Omniview's own releases, and nobody has a plugin's yet.
  const changes = forPerson(newsOf(release), platformHere()).map(
    ({ media: _media, alt: _alt, ...change }): Change => change,
  );
  const saysNothing =
    release.changes.length === 0 &&
    [release.summary, release.why, release.maintenance].every((part) => part === undefined);
  return changes.length === 0 && (release.changes.length > 0 || saysNothing) ? undefined : changes;
}

const isBreaking = ({ breaking }: Change): boolean => breaking === true;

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
  // What breaks is not looked for in the third card.
  const groups = byArea(changes).toSorted(
    ([, a], [, b]) => Number(b.some(isBreaking)) - Number(a.some(isBreaking)),
  );
  return (
    <div className={styles.release} data-ov-selectable="">
      {headline === undefined ? null : <Text as="p">{headline}</Text>}
      <Prose text={summary} />
      {changes.length > 0 ? (
        <>
          <KindBar changes={changes} />
          {changes.length <= SHORT || groups.length === 1 ? (
            <SectionCard title="Changes" level={4} count={changes.length}>
              <ChangeRows
                under={4}
                changes={changes}
                areas={groups.length === 1 ? undefined : areas}
              />
            </SectionCard>
          ) : (
            groups.map(([id, inside]) => (
              <SectionCard
                key={id}
                title={(areas[id]?.label ?? id) || 'Other'}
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
