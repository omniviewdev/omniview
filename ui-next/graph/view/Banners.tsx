import { Button, Notice } from '@omniviewdev/kit';
import type { Banner } from '../core/present';
import styles from './Page.module.css';

// What the page says about what it draws, over the view: each banner is a notice with its own tone, and the way out beside it. What a button does is the view's (`run`).

function BannerView<Action extends string>({ banner, run }: { readonly banner: Banner<Action>; readonly run: (action: Action) => void }) {
  return (
    <Notice
      tone={banner.tone}
      title={banner.title}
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

export function Banners<Action extends string>({ banners, run }: { readonly banners: ReadonlyArray<Banner<Action>>; readonly run: (action: Action) => void }) {
  return banners.length === 0 ? null : (
    <div className={styles.banners}>
      {banners.map((banner) => (
        <BannerView key={banner.id} banner={banner} run={run} />
      ))}
    </div>
  );
}
