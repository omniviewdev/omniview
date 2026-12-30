import type { HomeShelf } from './Home';
import { appHeading, FAVOURITES, folderHeading, LOOSE, type HomeModel } from './homeModel';
import { useCallback, useMemo, useState } from 'react';
import type { HomeLook, SaidHome } from '../../../shell/organization/types';

type Chosen = { readonly look: HomeLook; readonly answered: boolean };

/** A look with another laid over it. */
export function withLook(under: HomeLook, over: HomeLook): HomeLook {
  const named = new Set(over.folds?.map(({ heading }) => heading));
  return {
    by: over.by ?? under.by,
    folds: [
      ...(over.folds ?? []),
      ...(under.folds ?? []).filter(({ heading }) => !named.has(heading)),
    ],
  };
}

/** More connections than this hide what comes after them. */
const MANY = 30;

/** How Home looks by itself, as it did when it was opened. `own`: the person had a folder. */
type Settled = {
  readonly by: HomeModel['by'];
  readonly folds: ReadonlyMap<string, boolean>;
  readonly own: boolean;
  readonly said: boolean;
};

function shelvesOf(model: HomeModel): ReadonlyArray<readonly [heading: string, shelf: HomeShelf]> {
  return [
    [FAVOURITES, model.favourites],
    [LOOSE, model.loose],
    ...model.folders.map((folder) => [folderHeading(folder.key), folder] as const),
    ...model.groups.map((group) => [appHeading(group.plugin), group] as const),
    ...model.sorted.map((one) => [one.id, one] as const),
  ];
}

/** The look with what came since: nothing that was there is folded or grouped anew, and a new heading is closed only where it is long. The first folder that the person makes is shown. */
function settle(before: Settled | undefined, model: HomeModel, said: boolean): Settled {
  const own = model.folders.some(({ keeper }) => keeper === undefined);
  const shelves = shelvesOf(model);
  if (before === undefined || before.said !== said) {
    return {
      by: model.by,
      folds: new Map(shelves.map(([heading, { closed }]) => [heading, closed === true])),
      own,
      said,
    };
  }

  const late = shelves.filter(([heading]) => !before.folds.has(heading));
  return late.length === 0 && own === before.own
    ? before
    : {
        by: own && !before.own ? 'folder' : before.by,
        folds: new Map([
          ...before.folds,
          ...late.map(([heading, { rows }]) => [heading, rows.length > MANY] as const),
        ]),
        own,
        said,
      };
}

/**
 * How Home looks. While it is open that changes by what a person does and by nothing else: here, which is shown at once and holds until the host has kept it and says Home again, or in another window, which the host says (`SaidHome.look`). What the host did not take is
 * dropped, and without a host it holds for as long as the page is there. `ready`: what Home shows is known.
 */
export function useLook(
  model: HomeModel,
  ready: boolean,
  home: SaidHome | undefined,
  keep: ((look: HomeLook) => Promise<unknown>) | undefined,
): readonly [HomeLook, (look: HomeLook) => void] {
  const [settled, setSettled] = useState<Settled>();
  const now = ready ? settle(settled, model, home !== undefined) : settled;
  if (now !== settled) {
    setSettled(now);
  }

  const [chosen, setChosen] = useState<readonly Chosen[]>([]);
  const [seen, setSeen] = useState(home);
  if (seen !== home) {
    setSeen(home);
    if (chosen.some(({ answered }) => answered)) {
      setChosen(chosen.filter(({ answered }) => !answered));
    }
  }

  const look = useMemo(
    () =>
      [home?.look ?? {}, ...chosen.map((one) => one.look)].reduce<HomeLook>(
        withLook,
        now === undefined
          ? {}
          : { by: now.by, folds: [...now.folds].map(([heading, closed]) => ({ heading, closed })) },
      ),
    [chosen, home, now],
  );
  const choose = useCallback(
    (next: HomeLook): void => {
      if (keep === undefined) {
        setChosen((before) => [
          {
            look: before.reduce<HomeLook>((under, one) => withLook(under, one.look), {}),
            answered: false,
          },
          { look: next, answered: false },
        ]);
        return;
      }

      setChosen((before) => [...before, { look: next, answered: false }]);
      keep(next).then(
        () => {
          setChosen((before) =>
            before.map((one) => (one.look === next ? { ...one, answered: true } : one)),
          );
        },
        () => {
          setChosen((before) => before.filter((one) => one.look !== next));
        },
      );
    },
    [keep],
  );
  return [look, choose];
}
