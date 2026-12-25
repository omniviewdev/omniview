import { lazy, Suspense } from 'react';
import type { HostPageDefinition, HostPageProps } from '../../../plugins/host/hostPages';
import { OPERATIONS_ICON, OPERATIONS_WORDS } from '../../panel/operations/tool';
import { OPERATIONS_PAGE, runNameOf } from './route';

const Body = lazy(async () => import('./OperationsPage'));

const Page = (props: HostPageProps) => <Suspense fallback={null}><Body {...props} /></Suspense>;

/** Every operation as a page, and each of them as one: what the panel's tool shows, with more room. */
export const operationsPage: HostPageDefinition = {
  id: OPERATIONS_PAGE,
  title: OPERATIONS_WORDS.name,
  icon: OPERATIONS_ICON,
  Page,
  singleton: false,
  reuse: true,
  followsRoute: true,
  titleOf: (route) => runNameOf(route) ?? OPERATIONS_WORDS.name,
};
