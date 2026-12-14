import type { NavFile, NavFilePage } from '../../scripts/nav';
import type { PartPlacement } from '../LibraryFinder';
import type { PartDirectory } from '../Prose';

/** What every page that is not a component's is given. */
export type PageProps = {
  nav: NavFile;
  /** The page's entry in `nav.json`: its label, its count and what it says of itself. */
  page: NavFilePage;
  /** The label of the section the page is listed in (`Foundations`): its breadcrumb. */
  section: string;
  placements: ReadonlyMap<string, PartPlacement>;
  directory: PartDirectory;
};
