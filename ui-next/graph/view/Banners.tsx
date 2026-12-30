import { Button, Notice } from '@omniviewdev/kit';
import type { Banner } from '../core/present';
import styles from './Page.module.css';

// What the page says about what it draws, over the view: at most one banner (`present.ts` hands over one), a time or a few words and the way out. What stands after the title is a value (the moment the graph is as of, when the history starts, the kinds that were not observed). Its sentence is the notice's description, for assistive technology: a banner has no tip. What a button does is the view's (`run`).

function BannerView<Action extends string>({
  banner,
  run,
}: {
  readonly banner: Banner<Action>;
  readonly run: (action: Action) => void;
}) {
  return (
    <Notice
      tone={banner.tone}
      icon={banner.icon}
      title={banner.title}
      description={banner.description}
      actions={
        banner.actions.length === 0 ? undefined : (
          <>
            {banner.actions.map((action) => (
              <Button
                key={action.id}
                size="row"
                onClick={() => {
                  run(action.id);
                }}
              >
                {action.label}
              </Button>
            ))}
          </>
        )
      }
    >
      {banner.message}
    </Notice>
  );
}

export function Banners<Action extends string>({
  banners,
  run,
}: {
  readonly banners: ReadonlyArray<Banner<Action>>;
  readonly run: (action: Action) => void;
}) {
  const [banner] = banners;
  return banner === undefined ? null : (
    <div className={styles.banners}>
      <BannerView banner={banner} run={run} />
    </div>
  );
}
