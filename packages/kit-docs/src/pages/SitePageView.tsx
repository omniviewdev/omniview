import { lazy, type ComponentType, type LazyExoticComponent } from 'react';
import type { PageId } from '../../scripts/pages';
import type { PageProps } from './types';
import './pages.css';

// A page's code is read when the page is opened: the overview and the components do not carry the grids of the icons or the matrix of the colours.
const views: Record<PageId, LazyExoticComponent<ComponentType<PageProps>>> = {
  overview: lazy(() => import('./Overview')),
  tokens: lazy(() => import('./Tokens')),
  colors: lazy(() => import('./Colors')),
  typography: lazy(() => import('./Typography')),
  icons: lazy(() => import('./Icons')),
  themes: lazy(() => import('./Themes')),
  props: lazy(() => import('./PropsIndex')),
  api: lazy(() => import('./ApiIndex')),
};

export function SitePageView(props: PageProps) {
  const View = views[props.page.id];
  return <View {...props} />;
}
