import amazonwebservicesDark from './artwork/amazonwebservices-dark.svg?raw';
import amazonwebservicesLight from './artwork/amazonwebservices-light.svg?raw';
import bitbucketDark from './artwork/bitbucket-dark.svg?raw';
import bitbucketLight from './artwork/bitbucket-light.svg?raw';
import cloudflare from './artwork/cloudflare.svg?raw';
import digitalocean from './artwork/digitalocean.svg?raw';
import docker from './artwork/docker.svg?raw';
import git from './artwork/git.svg?raw';
import githubDark from './artwork/github-dark.svg?raw';
import githubLight from './artwork/github-light.svg?raw';
import gitlab from './artwork/gitlab.svg?raw';
import googlecloud from './artwork/googlecloud.svg?raw';
import herokuDark from './artwork/heroku-dark.svg?raw';
import herokuLight from './artwork/heroku-light.svg?raw';
import postgresqlBlue from './artwork/PostgreSQL_logo.1color_blue.svg?raw';
import postgresqlWhite from './artwork/PostgreSQL_logo.1color_white.svg?raw';
import kubernetesColor from './artwork/kubernetes-icon-color.svg?raw';
import linode from './artwork/linode.svg?raw';
import microsoftazure from './artwork/microsoftazure.svg?raw';
import microsoftsqlserverDark from './artwork/microsoftsqlserver-dark.svg?raw';
import microsoftsqlserverLight from './artwork/microsoftsqlserver-light.svg?raw';
import mongodb from './artwork/mongodb.svg?raw';
import mysql from './artwork/mysql.svg?raw';
import redis from './artwork/redis.svg?raw';
import vaultDark from './artwork/vault-dark.svg?raw';
import vaultLight from './artwork/vault-light.svg?raw';

// The brand marks the kit draws. A mark is the brand's official artwork, in the version that suits the surface: Kubernetes and PostgreSQL are the owner's own files, byte for byte; the others are the Simple Icons drawing of the brand (CC0, the path is
// not changed) filled with the brand's colour, or with the brand's one-colour black or white where its colour would not show on the surface. Every file is pinned by a hash in the tests, and a mark is never recoloured, redrawn, cropped or
// combined at run time. `docs/ui-next/brand-marks/` has the source, the colours and the guideline of each mark, and the packaged `NOTICE` names the owner. Adding one starts there.

/** A mark's artwork as images: the version for a light surface and the one for a dark surface. */
type BrandMarkArtwork = {
  /** The name the owner writes. */
  readonly name: string;
  /** The version for a light surface, as a data URL of the file (the same file as `onDark` when one version suits both). */
  readonly onLight: string;
  /** The version for a dark surface, as a data URL of the file. */
  readonly onDark: string;
  /** The version for an icon-only place (the rail): the dark version on a plate, as a data URL of a 24 px image. */
  readonly onPlate: string;
};

/** The colour of the plate an icon-only place draws a mark on (the rail): near black in every theme, so that the dark version of every mark keeps a contrast of 3 or more with it, whatever the rail's own fill is (the rail, the pointer over it, the open place). */
export const BRAND_PLATE = '#111214';

/** The dark version of a mark on a rounded plate, 24 px: the mark is 16 px in the middle of it, as it is in a tile of 20. */
const plated = (darkUrl: string): string =>
  dataUrl(
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><rect width="24" height="24" rx="5" fill="${BRAND_PLATE}"/><image x="4" y="4" width="16" height="16" href="${darkUrl}"/></svg>`,
  );

const dataUrl = (svg: string): string => `data:image/svg+xml,${encodeURIComponent(svg)}`;

/** One file that suits both surfaces. */
const both = (name: string, svg: string): BrandMarkArtwork => ({
  name,
  onLight: dataUrl(svg),
  onDark: dataUrl(svg),
  onPlate: plated(dataUrl(svg)),
});

/** Two files: the version for a light surface and the one for a dark surface. */
const pair = (name: string, light: string, dark: string): BrandMarkArtwork => ({
  name,
  onLight: dataUrl(light),
  onDark: dataUrl(dark),
  onPlate: plated(dataUrl(dark)),
});

/** The id of a brand mark: the lower-case name of the brand, as Simple Icons spells it. */
export type BrandMarkId =
  | 'amazonwebservices'
  | 'bitbucket'
  | 'cloudflare'
  | 'digitalocean'
  | 'docker'
  | 'git'
  | 'github'
  | 'gitlab'
  | 'googlecloud'
  | 'heroku'
  | 'kubernetes'
  | 'linode'
  | 'microsoftazure'
  | 'microsoftsqlserver'
  | 'mongodb'
  | 'mysql'
  | 'postgresql'
  | 'redis'
  | 'vault';

export const BRAND_MARKS: Readonly<Record<BrandMarkId, BrandMarkArtwork>> = {
  // Two tones: the lettering follows the theme (navy on light, white on dark) and the smile is the brand's orange on both.
  amazonwebservices: pair('Amazon Web Services', amazonwebservicesLight, amazonwebservicesDark),
  bitbucket: pair('Bitbucket', bitbucketLight, bitbucketDark),
  cloudflare: both('Cloudflare', cloudflare),
  digitalocean: both('DigitalOcean', digitalocean),
  docker: both('Docker', docker),
  git: both('Git', git),
  github: pair('GitHub', githubLight, githubDark),
  gitlab: both('GitLab', gitlab),
  googlecloud: both('Google Cloud', googlecloud),
  heroku: pair('Heroku', herokuLight, herokuDark),
  // The owner's colour icon (blue heptagon, white wheel) has its own colour and reads on a light and a dark surface alike: the same file serves both.
  kubernetes: both('Kubernetes', kubernetesColor),
  linode: both('Linode', linode),
  microsoftazure: both('Microsoft Azure', microsoftazure),
  microsoftsqlserver: pair('Microsoft SQL Server', microsoftsqlserverLight, microsoftsqlserverDark),
  mongodb: both('MongoDB', mongodb),
  mysql: both('MySQL', mysql),
  postgresql: pair('PostgreSQL', postgresqlBlue, postgresqlWhite),
  redis: both('Redis', redis),
  vault: pair('HashiCorp Vault', vaultLight, vaultDark),
};

/** Every brand mark the kit draws. */
export const BRAND_MARK_IDS = Object.keys(BRAND_MARKS) as readonly BrandMarkId[];

/**
 * The name a plugin manifest gives its icon (`icon:` of plugin.yaml: a React Icons name of the Simple Icons set) for each brand the kit has a mark for. A manifest that names one of these is the brand's product, and every place that draws the plugin draws the brand's mark.
 * Keyed by id, so that a mark cannot be added without the name its manifests use. The name is `Si` and the id with its first letter in capitals.
 */
const SIMPLE_ICON_NAMES: Readonly<Record<BrandMarkId, string>> = {
  amazonwebservices: 'SiAmazonwebservices',
  bitbucket: 'SiBitbucket',
  cloudflare: 'SiCloudflare',
  digitalocean: 'SiDigitalocean',
  docker: 'SiDocker',
  git: 'SiGit',
  github: 'SiGithub',
  gitlab: 'SiGitlab',
  googlecloud: 'SiGooglecloud',
  heroku: 'SiHeroku',
  kubernetes: 'SiKubernetes',
  linode: 'SiLinode',
  microsoftazure: 'SiMicrosoftazure',
  microsoftsqlserver: 'SiMicrosoftsqlserver',
  mongodb: 'SiMongodb',
  mysql: 'SiMysql',
  postgresql: 'SiPostgresql',
  redis: 'SiRedis',
  vault: 'SiVault',
};

/** The brand mark a manifest's `icon` names, or `undefined` for a name that is no brand the kit has a mark for. */
export function brandMarkOfIconName(name: unknown): BrandMarkId | undefined {
  return BRAND_MARK_IDS.find((id) => SIMPLE_ICON_NAMES[id] === name);
}

/** Whether `id` names a brand mark the kit draws. */
export function isBrandMarkId(id: unknown): id is BrandMarkId {
  return typeof id === 'string' && Object.hasOwn(BRAND_MARKS, id);
}

/** The artwork of a mark. Kit-internal. */
export const brandMarkArtwork = (id: BrandMarkId): BrandMarkArtwork => BRAND_MARKS[id];
