# Simple Icons marks

The brand marks of the kit that are not the owner's own files: the [Simple Icons](https://simpleicons.org) drawing of the brand (a single `viewBox="0 0 24 24"` path, published under CC0 1.0), taken from the Simple Icons release named for each mark below, in `packages/kit/src/components/BrandMark/artwork/`. Id of each mark: the Simple Icons slug; a plugin names it in its manifest as `Si` and the slug with its first letter in capitals (`icon: SiVault`).

Owner's decision, 2026-12-14: the host draws the brands' marks everywhere it draws the brand's product, and the brands' published trademark text is not a condition of that (it had excluded these brands in the first reading of 2026-12-09; the "Decisions" table of the README says so). The trademarks belong to their owners, named in `packages/kit/NOTICE`; showing a mark says that a credential or a plugin is for that brand's product and nothing more.

## Source

These are third-party drawings of the brands' logos (Simple Icons, CC0), not the owners' own files, with the brand's colour added. The drawing is each mark's path as Simple Icons publishes it, byte for byte (the `pathSha` below is the sha256 of the `d` attribute). Five marks come from an older release because the current set no longer has them (the current Simple Icons set has no Amazon Web Services, Microsoft Azure, Microsoft SQL Server, Linode or Heroku drawing); the Docker mark is the whale of release 15.0.0, the one the brand still uses, and not the abstract one of 16.x. Each file is one SVG built from that path with the brand's colour set as `fill`, and nothing else added (a `<title>` of the brand's name). The Amazon Web Services drawing is one path with the lettering and the smile apart as sub-paths; the file draws them as two paths, cut where the smile begins (`M21.698`), so that the lettering takes the theme's colour and the smile its own.

## Colours

The colour is the one Simple Icons gives the brand (its `hex`). A colour that would disappear into the surface of a scheme is replaced, for that scheme only, by the one-colour black or white of the brand, or by the lighter shade of the brand's blue for a dark surface; a test holds every version to a contrast of 1.9 or more with the island of every theme of its scheme (the Amazon smile, the brand's orange on white, is just under 2.0 and stays: it is the brand's own).

| Mark | Light surface | Dark surface |
|---|---|---|
| Amazon Web Services | lettering #232F3E, smile #FF9900 | lettering #FFFFFF, smile #FF9900 |
| HashiCorp Vault | #000000 (the brand's yellow #FFEC6E is 1.1 on white) | #FFEC6E |
| GitHub | #181717 | #FFFFFF (#181717 is 1.0 on dark) |
| Heroku | #430098 | #FFFFFF (#430098 is 1.1 on dark) |
| Bitbucket | #0052CC | #2684FF (Atlassian's lighter blue; #0052CC is 2.2 on dark) |
| Microsoft SQL Server | #CC2927 | #FFFFFF (the brand's white version; #CC2927 is 2.8 on dark) |
| every other mark | the brand's colour | the same |

## Marks

Each mark: where its drawing is, where the brand states how it may be used, the files and the sha256 of each.

### Amazon Web Services

- Id `amazonwebservices`, manifest icon `SiAmazonwebservices`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/14.15.0/icons/amazonwebservices.svg (Simple Icons 14.15.0), `pathSha` `b213d8eb43c0209ebf1b37bc435ad4a54983870c2d27fa9461ce715bc412158c`.
- Guideline: https://aws.amazon.com/trademark-guidelines/
- `amazonwebservices-light.svg`, sha256 `adf19eba121ba32cafffe6d9363182c5b8e9361dce1f0e9b25ed5affe4bfa287`.
- `amazonwebservices-dark.svg`, sha256 `996cc70ee6126dcc8cc83aea82185741132d4329e4c5e6dda41c2d45c24ead5d`.

### Bitbucket

- Id `bitbucket`, manifest icon `SiBitbucket`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/bitbucket.svg (Simple Icons 16.41.0), `pathSha` `a914d47e079dfde750e96deefec8f3934e6079467837c897864db090c7c13163`.
- Guideline: https://www.atlassian.com/legal/trademark
- `bitbucket-light.svg`, sha256 `b9cce8ed464148f079ead3c009722cb29a8493405201db32432e6b9882311936`.
- `bitbucket-dark.svg`, sha256 `ce80a0ba7b843617ce0996fe9951148c1ea454c331d2909bdccb9bdcd88525f0`.

### Cloudflare

- Id `cloudflare`, manifest icon `SiCloudflare`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/cloudflare.svg (Simple Icons 16.41.0), `pathSha` `4f9af9da05c9e489f71689bf7e1570237a1e97092309df86f6d7f9fedb8ef94a`.
- Guideline: https://www.cloudflare.com/trademark/
- `cloudflare.svg`, sha256 `696470e1f30270f8ee10020f31325cfe0b47b99e0ec725c30253d2d80d3b607b`.

### DigitalOcean

- Id `digitalocean`, manifest icon `SiDigitalocean`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/digitalocean.svg (Simple Icons 16.41.0), `pathSha` `a04d7efdc4d9b053bab99cc2a68b01b4add4079ccadf5b3ff0e6b7199e90a9d3`.
- Guideline: https://www.digitalocean.com/legal/trademark-usage-guidelines
- `digitalocean.svg`, sha256 `cb54407c10ecd32ba8455bd3c49a2fed4576618cd1cbf348d7258819a5721f04`.

### Docker

- Id `docker`, manifest icon `SiDocker`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/15.0.0/icons/docker.svg (Simple Icons 15.0.0), `pathSha` `484488a1e384291d1bd1937b2aee4da83821d2fb283b2b51c737282d95a8ffbf`.
- Guideline: https://www.docker.com/legal/trademark-guidelines/
- `docker.svg`, sha256 `1a0c7118737297f3e4e9fe2cedde4651aa7be358b53f0a72d58d3cdada4854a7`.

### Git

- Id `git`, manifest icon `SiGit`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/git.svg (Simple Icons 16.41.0), `pathSha` `ed516395255004961b34e6fb9f96a08c9d31ddcda52e2b532aee004b31e27ef6`.
- Guideline: https://git-scm.com/about/trademark
- `git.svg`, sha256 `ff9dd7003a5f06c7122871bbdb0c64a2f8a0778cc77258156c3b9cf243318e8b`.

### GitHub

- Id `github`, manifest icon `SiGithub`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/github.svg (Simple Icons 16.41.0), `pathSha` `d82e21f6c9bfbfd889fed4b8d8604121be1d364ef75b7fe42cc9c0b8737ae529`.
- Guideline: https://brand.github.com/foundations/logo
- `github-light.svg`, sha256 `d9faea51afcd8fcea4c4ce6cedad47ed3cd28ee2a80b80d88083b27dd4ef7f83`.
- `github-dark.svg`, sha256 `343cf3c4b8029304c267eb3d90025e739abffd6c4fbeca83c559bb9bb5abbd5d`.

### GitLab

- Id `gitlab`, manifest icon `SiGitlab`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/gitlab.svg (Simple Icons 16.41.0), `pathSha` `d5cc7c0ac24b9d9168a6ff0022c7a1914d488ed0dbe62e7d09e14a8e2bc55e8b`.
- Guideline: https://handbook.gitlab.com/handbook/marketing/brand-experience/trademark-guidelines/
- `gitlab.svg`, sha256 `c0c1c49b2525cc0496f9343300dbb3e2abd3ae0bb2ef66504e59f55a432a5646`.

### Google Cloud

- Id `googlecloud`, manifest icon `SiGooglecloud`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/googlecloud.svg (Simple Icons 16.41.0), `pathSha` `02705ab00c85f0d299522202c334f7c85852b057f0297b93484a00adb375f56e`.
- Guideline: https://services.google.com/fh/files/misc/external_customer_co_branding_eligibility.pdf
- `googlecloud.svg`, sha256 `870de3026e13979bba41f47193dd0e58f81f47a9981f8b2923c729f5dbb60759`.

### Heroku

- Id `heroku`, manifest icon `SiHeroku`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/15.0.0/icons/heroku.svg (Simple Icons 15.0.0), `pathSha` `489f3f58c4fa1064a098080a015747329b477bb81cc8bdf755a12fd592ac7090`.
- Guideline: https://www.heroku.com/policy/trademark/
- `heroku-light.svg`, sha256 `1d2f3321a74557e65beb421b55b5f1c56b91fea32acacbcb545d114c782cdf6a`.
- `heroku-dark.svg`, sha256 `14a3fe88028fb9cf5efb714431fbe46efe674974c1f0fc29c3576eec5106f786`.

### Linode

- Id `linode`, manifest icon `SiLinode`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/8.15.0/icons/linode.svg (Simple Icons 8.15.0), `pathSha` `7c0a82f4e746975fea5c77d96e3631fd73ceeb8f9d7f17188c509567671a7388`.
- Guideline: https://www.akamai.com/newsroom/media-resources
- `linode.svg`, sha256 `4e84b818ae55d7ef875a87e80f4b9b6c9086b73d42c6eacd8b5dd20b36791d75`.

### Microsoft Azure

- Id `microsoftazure`, manifest icon `SiMicrosoftazure`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/9.21.0/icons/microsoftazure.svg (Simple Icons 9.21.0), `pathSha` `ffaa1c196941eb10dca73582ed856a26f2dfc0817fe5efc8840c3e250b38c426`.
- Guideline: https://www.microsoft.com/legal/intellectualproperty/Trademarks
- `microsoftazure.svg`, sha256 `7f4366691cd1a09c10245dbe908aa53ecd92ae8b4d56d01555ed7efc87451b15`.

### Microsoft SQL Server

- Id `microsoftsqlserver`, manifest icon `SiMicrosoftsqlserver`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/9.21.0/icons/microsoftsqlserver.svg (Simple Icons 9.21.0), `pathSha` `ac0ff3139ff3fda1b381d7f5ec7206a3827ecc2f2f992c9b7a0ab34919dd3564`.
- Guideline: https://www.microsoft.com/legal/intellectualproperty/Trademarks
- `microsoftsqlserver-light.svg`, sha256 `225c743328cba1049bf579acafd017b7b17073953df8b112b25e2213b9bc5dde`.
- `microsoftsqlserver-dark.svg`, sha256 `686b259fa6176a81c01672f251927fe5822af6750c99d4238ed075dcd39592a2`.

### MongoDB

- Id `mongodb`, manifest icon `SiMongodb`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/mongodb.svg (Simple Icons 16.41.0), `pathSha` `255b6e4a81ec25b116e26813637b5999a71d5f3caf19529bcf630ada76b8e543`.
- Guideline: https://www.mongodb.com/legal/trademark-usage-guidelines
- `mongodb.svg`, sha256 `e2d8dea13d78a744a862ca27e210754ebe9424ba30788f4c19ea6623f63c9d52`.

### MySQL

- Id `mysql`, manifest icon `SiMysql`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/mysql.svg (Simple Icons 16.41.0), `pathSha` `04edeb41f6f1c3e5d2d9b997a1b20442c3561cd1036df5fb8abc96cb73bae04c`.
- Guideline: https://www.mysql.com/about/legal/logos.html
- `mysql.svg`, sha256 `27b60ef74ac7888416e13ec43eff283130eab2cffb2ff830a30b5f979022fa0e`.

### Redis

- Id `redis`, manifest icon `SiRedis`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/redis.svg (Simple Icons 16.41.0), `pathSha` `0fe8c99bfd5af6e4b8823c81f05c14fba27fbd1e7dc21c0b07f658daa64c50da`.
- Guideline: https://redis.io/legal/trademark-policy/
- `redis.svg`, sha256 `ed4d09fdf98f4eb16da8f3f8ec3ecf52474185fd9278e57fb9d8e5fcc22991cb`.

### HashiCorp Vault

- Id `vault`, manifest icon `SiVault`.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/vault.svg (Simple Icons 16.41.0), `pathSha` `50e386e49da4f9e1ceed88d7b286a28c248eb485d88610724c639a1d18bba908`.
- Guideline: https://www.hashicorp.com/trademark-policy
- `vault-light.svg`, sha256 `7d49e12288f774e94b3557e2c52829b79360e19717868b5a5453806b71bb7174`.
- `vault-dark.svg`, sha256 `a610d1e25a5d6ff4a373d079a93f8501aa968bfc4a7e72201811ff8dd13c0b7d`.

## Marks of one page

A mark that only one page draws is not part of the kit, which every start of the window loads. It is a file of that page (`ui-next/shell/data-sources-page/parts/marks/`), fetched when the mark is drawn, found by the name a plugin writes for its icon, and pinned by the test beside it. One colour serves every theme: the brand's own.

### Grafana

- Manifest icon `SiGrafana`, colour #F46800.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/grafana.svg (Simple Icons 16.41.0), `pathSha` `4cfc13e9da711c4e1e010e8ce599bce72f5833396b83a68a4fa2725a5550cf71`.
- Guideline: https://grafana.com/trademark-policy/
- `grafana.svg`, sha256 `199f0070a0dcbc303859df756295e029886ca3b5f80e02370ff9b3544a3a87be`.

### Prometheus

- Manifest icon `SiPrometheus`, colour #E6522C.
- Drawing: https://github.com/simple-icons/simple-icons/blob/16.41.0/icons/prometheus.svg (Simple Icons 16.41.0), `pathSha` `c6f8c57d2c2979379475418ad735f9e34bf3b16ecb5c83333b9e99484b647eff`.
- Guideline: https://www.linuxfoundation.org/legal/trademark-usage
- `prometheus.svg`, sha256 `29cc5c6fd8edbe14f3c3fb3b443b72d18b9485f83099e5e026458aabb38e8341`.

## Rules followed

- The path is never edited, redrawn, cropped or combined: a test holds the sha256 of every file, and the kit (`BrandMark`) or the page that holds the file draws it as an image; nothing recolours it at run time.
- A mark is drawn only for a credential kind or a plugin that is the brand's product (the kind table of the Credentials page, `core/brands.ts`; the `icon` of a plugin's manifest), beside its name, at 16 or 20 px, as decoration hidden from assistive technology.
- It is never Omniview's own mark, never part of a product, business or domain name, and never next to another mark in one box.
- The attribution of each trademark is in `packages/kit/NOTICE`.

## Open points for the owner

- The brands' own texts (README, "Decisions") ask for approval, or forbid the logo, for several of these brands; the owner decided on 2026-12-14 that this does not hold the marks back. This note does not argue for or against that.
- The current Simple Icons set has no Amazon Web Services, Microsoft Azure, Microsoft SQL Server, Linode or Heroku drawing; the kit keeps the drawing of the last release that had each, and a manifest that names one of them keeps its mark.
- MySQL is the dolphin only: the two subpaths of the Simple Icons drawing that are the dolphin and its eye (the lettering's subpaths are dropped, each subpath's start made absolute so that it draws where it did), in a viewBox cropped to them (`14.15 3.75 9.95 9.95`), so that it reads at 16 px. The MySQL file is therefore not the path as published, and the test holds its hash.
- The MySQL card is for "MySQL or MariaDB"; it draws the MySQL mark.
