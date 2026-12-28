// The catalog of kinds of credential a person may enter: what New credential offers before it asks for anything, and the one place the page names the products they are for. A kind is a preset over one of the SDK's canonical types (the SDK's `credential.presentation.v1`
// gives each its title, fields and formats): the type, its schema and the host's check of the material stay the authority, and a kind may only TIGHTEN them (relabel a field, give it a line, an example or a default, hide a field that may be left empty, make such a field required,
// hold what is typed to a prefix). It adds no field, changes no secret, and names a type that exists. What the record keeps is the type and its material: a kind is an entry-time choice, and a credential entered by one is told by its type afterwards.
//
// Built-in kinds name real products ("Kubernetes bearer token", the help that says a token comes from a service account): this is the page's one file that may, and the vocabulary guard (`packages/kit/lint/vocabulary.mjs`) says so for this file and its test and for no other.

/** The glyphs a kind's tile is drawn with, which are all in the kit's registry (the compiler holds this list to `IconName` where the page draws them). */
export type KindIcon =
  | 'cloud'
  | 'ship'
  | 'database'
  | 'square-terminal'
  | 'git-branch'
  | 'shield-check'
  | 'key-round'
  | 'lock'
  | 'scroll-text'
  | 'globe'
  | 'code'
  | 'clock';

/** The hues of a tile, all in the kit's `KindTileTone`. */
export type KindTone = 'orange' | 'blue' | 'teal' | 'purple' | 'pink' | 'green' | 'neutral';

export type KindTile = { readonly icon: KindIcon; readonly tone: KindTone };

/** The SDK's closed list of categories (`credential.presentation.v1`), in the order the gallery shows its groups, each as a person reads it and with the tile its group and its kinds are drawn with. */
export const CATEGORIES = [
  { id: 'cloud', title: 'Cloud', tile: { icon: 'cloud', tone: 'orange' } },
  { id: 'kubernetes', title: 'Kubernetes', tile: { icon: 'ship', tone: 'blue' } },
  { id: 'database', title: 'Databases', tile: { icon: 'database', tone: 'teal' } },
  { id: 'source-control', title: 'Source control', tile: { icon: 'git-branch', tone: 'pink' } },
  { id: 'ssh', title: 'SSH', tile: { icon: 'square-terminal', tone: 'purple' } },
  { id: 'login', title: 'Logins', tile: { icon: 'lock', tone: 'purple' } },
  { id: 'token', title: 'Tokens', tile: { icon: 'key-round', tone: 'blue' } },
  { id: 'certificate', title: 'Certificates', tile: { icon: 'shield-check', tone: 'green' } },
  { id: 'other', title: 'Other', tile: { icon: 'scroll-text', tone: 'neutral' } },
] as const satisfies ReadonlyArray<{
  readonly id: string;
  readonly title: string;
  readonly tile: KindTile;
}>;

export type CategoryId = (typeof CATEGORIES)[number]['id'];

/** The category of an id a plugin declares: one of the closed list, else none. */
export function categoryOf(id: string): CategoryId | undefined {
  return CATEGORIES.find((category) => category.id === id)?.id;
}

/** What a kind says of one field of its type. Every member only tightens what the type declares. */
export type FieldPreset = {
  /** The section of the form the field is in (a name of the kind's `groups`). */
  readonly group?: string;
  readonly label?: string;
  readonly help?: string;
  /** An example, shown where the field is empty and never sent. Never for a secret the type declares. */
  readonly placeholder?: string;
  /** What the form starts the field with: a plain field only. */
  readonly initial?: string;
  /** Makes a field that may be left empty a required one. */
  readonly required?: true;
  /** Leaves out a field that may be left empty. */
  readonly hidden?: true;
  /** A format where the type declares none (or plain text or bytes): what the value looks like, held as a warning. */
  readonly format?: string;
  /** What the value begins with, held as a warning: the line says what is wrong and what to do. */
  readonly starts?: { readonly with: readonly string[]; readonly say: string };
};

export type Kind = {
  readonly id: string;
  readonly title: string;
  /** One line that says what it is. */
  readonly description: string;
  readonly category: CategoryId;
  /** The canonical type the material is of, by id. */
  readonly type: string;
  /** Other words a person may look for it by. */
  readonly keywords: readonly string[];
  /** Overrides the tile of the category. */
  readonly tile?: KindTile;
  /** What the form says of the credential's name, where the kind has more to say than "Name". */
  readonly name?: {
    readonly label?: string;
    readonly help?: string;
    readonly placeholder?: string;
  };
  /** The sections of the form, in order, where the kind has more to say than the type's own. */
  readonly groups?: ReadonlyArray<{ readonly name: string; readonly title: string }>;
  /** The fields the kind changes, by the name the type declares. */
  readonly fields: Readonly<Record<string, FieldPreset>>;
};

const TOKEN_HELP = 'Sent as the token is given.';
const LOGIN_GROUP = [{ name: 'login', title: 'Login' }] as const;
const login = (username: FieldPreset = {}, password: FieldPreset = {}): Kind['fields'] => ({
  username: { group: 'login', ...username },
  password: { group: 'login', ...password },
});
const bearer = (token: FieldPreset): Kind['fields'] => ({ token });

/**
 * The kinds, by category in the order of `CATEGORIES`, and in each category in the order a person looks for them. Titles are in sentence case. Every canonical type has at least one kind (a test holds it), so that every type a person may enter can be chosen.
 */
export const KINDS: readonly Kind[] = [
  {
    id: 'aws.access-keys',
    title: 'AWS access keys',
    description: 'A long-lived key pair of an IAM user.',
    category: 'cloud',
    type: 'core.aws-credentials/v1',
    keywords: ['aws', 'amazon', 'iam', 'akia', 'access key'],
    groups: [{ name: 'keys', title: 'Access keys' }],
    fields: {
      access_key_id: {
        group: 'keys',
        starts: {
          with: ['AKIA'],
          say: 'A long-lived key ID starts with AKIA. For ASIA, use temporary credentials.',
        },
      },
      secret_access_key: { group: 'keys' },
      session_token: { hidden: true },
    },
  },
  {
    id: 'aws.session',
    title: 'AWS temporary credentials',
    description: 'A key pair with a session token, from STS or single sign-on.',
    category: 'cloud',
    type: 'core.aws-credentials/v1',
    keywords: ['aws', 'amazon', 'sts', 'asia', 'session', 'sso', 'assume role'],
    groups: [{ name: 'keys', title: 'Access keys' }],
    fields: {
      access_key_id: {
        group: 'keys',
        starts: {
          with: ['ASIA'],
          say: 'A temporary key ID starts with ASIA. For AKIA, use access keys.',
        },
      },
      secret_access_key: { group: 'keys' },
      session_token: {
        group: 'keys',
        required: true,
        help: 'From STS (get-session-token or assume-role) or single sign-on. It expires: replace it when it does.',
      },
    },
  },
  {
    id: 'cloud.digitalocean',
    title: 'DigitalOcean token',
    description: 'A personal access token for the DigitalOcean API.',
    category: 'cloud',
    type: 'core.bearer/v1',
    keywords: ['digitalocean', 'digital ocean', 'droplet', 'doctl'],
    fields: bearer({
      label: 'Personal access token',
      help: 'Create one under API in the DigitalOcean control panel.',
    }),
  },
  {
    id: 'cloud.linode',
    title: 'Linode token',
    description: 'A personal access token for the Linode API.',
    category: 'cloud',
    type: 'core.bearer/v1',
    keywords: ['linode', 'akamai'],
    fields: bearer({
      label: 'Personal access token',
      help: 'Create one under API Tokens in the Linode account settings.',
    }),
  },
  {
    id: 'cloud.cloudflare',
    title: 'Cloudflare API token',
    description: 'A scoped token for the Cloudflare API.',
    category: 'cloud',
    type: 'core.bearer/v1',
    keywords: ['cloudflare', 'dns', 'workers'],
    fields: bearer({
      label: 'API token',
      help: 'A scoped token is safer than the global key. Create one under API Tokens in your profile.',
    }),
  },
  {
    id: 'cloud.heroku',
    title: 'Heroku API key',
    description: 'An API key for the Heroku platform API.',
    category: 'cloud',
    type: 'core.bearer/v1',
    keywords: ['heroku'],
    fields: bearer({
      label: 'API key',
      help: 'From your account settings, or heroku authorizations:create.',
    }),
  },
  {
    id: 'k8s.token',
    title: 'Kubernetes bearer token',
    description: "A service account or OIDC token for a cluster's API.",
    category: 'kubernetes',
    type: 'core.bearer/v1',
    keywords: ['kubernetes', 'k8s', 'cluster', 'service account', 'serviceaccount'],
    fields: bearer({
      help: 'A service account or OIDC token. It is sent as Authorization: Bearer.',
    }),
  },
  {
    id: 'k8s.client-cert',
    title: 'Kubernetes client certificate',
    description: "A client certificate and key for a cluster's API.",
    category: 'kubernetes',
    type: 'core.x509/v1',
    keywords: ['kubernetes', 'k8s', 'cluster', 'kubeconfig', 'client certificate'],
    groups: [
      { name: 'certificate', title: 'Client certificate' },
      { name: 'key', title: 'Client key' },
    ],
    fields: {
      certificate_chain: {
        group: 'certificate',
        label: 'Client certificate',
        help: 'The client-certificate-data of the kubeconfig, as PEM: decode the base64 first.',
      },
      private_key: {
        group: 'key',
        label: 'Client key',
        help: 'The client-key-data of the kubeconfig, as PEM: decode the base64 first.',
      },
    },
  },
  {
    id: 'db.postgres',
    title: 'PostgreSQL login',
    description: 'A user name and password for a PostgreSQL server.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['postgres', 'postgresql', 'psql', 'sql'],
    groups: LOGIN_GROUP,
    fields: login({ help: 'The role name.', placeholder: 'postgres' }),
  },
  {
    id: 'db.mysql',
    title: 'MySQL or MariaDB login',
    description: 'A user name and password for a MySQL or MariaDB server.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['mysql', 'mariadb', 'sql'],
    groups: LOGIN_GROUP,
    fields: login({ placeholder: 'root' }),
  },
  {
    id: 'db.mongodb',
    title: 'MongoDB login',
    description: 'A user name and password for a MongoDB deployment.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['mongo', 'mongodb', 'nosql'],
    groups: LOGIN_GROUP,
    fields: login({ help: 'A user of the authentication database.', placeholder: 'admin' }),
  },
  {
    id: 'db.redis',
    title: 'Redis login',
    description: 'An ACL user and password for a Redis server.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['redis', 'valkey', 'cache'],
    groups: LOGIN_GROUP,
    fields: login({
      help: 'An ACL user (Redis 6 and later). Use default for a server that asks for a password only.',
      initial: 'default',
    }),
  },
  {
    id: 'db.sqlserver',
    title: 'SQL Server login',
    description: 'A user name and password for a SQL Server instance.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['sql server', 'sqlserver', 'mssql', 'microsoft'],
    groups: LOGIN_GROUP,
    fields: login({ placeholder: 'sa' }),
  },
  {
    id: 'db.login',
    title: 'Database login',
    description: 'A user name and password for any other database or broker.',
    category: 'database',
    type: 'core.basic/v1',
    keywords: ['database', 'cassandra', 'elasticsearch', 'neo4j', 'cockroach', 'rabbitmq', 'kafka'],
    groups: LOGIN_GROUP,
    fields: login(),
  },
  {
    id: 'db.uri',
    title: 'Connection string',
    description: 'One address with the login in it, for a plugin that takes it whole.',
    category: 'database',
    type: 'core.opaque/v1',
    keywords: ['connection string', 'uri', 'url', 'dsn', 'database'],
    fields: {
      value: {
        label: 'Connection string',
        format: 'uri',
        placeholder: 'postgres://user:password@db.example.com:5432/app',
        help: 'It has the password in it. Only a plugin that takes an opaque value can use it.',
      },
    },
  },
  {
    id: 'git.github-token',
    title: 'GitHub token',
    description: 'A personal access token, classic or fine-grained.',
    category: 'source-control',
    type: 'core.bearer/v1',
    keywords: ['github', 'git', 'pat', 'ghp'],
    fields: bearer({
      label: 'Personal access token',
      placeholder: 'ghp_xxxxxxxxxxxxxxxxxxxx',
      help: 'Classic (ghp_) or fine-grained (github_pat_).',
      starts: {
        with: ['ghp_', 'github_pat_', 'gho_', 'ghu_', 'ghs_', 'ghr_'],
        say: 'A GitHub token starts with ghp_ or github_pat_. Check this one.',
      },
    }),
  },
  {
    id: 'git.gitlab-token',
    title: 'GitLab token',
    description: 'A personal, project or group access token.',
    category: 'source-control',
    type: 'core.bearer/v1',
    keywords: ['gitlab', 'git', 'pat', 'glpat'],
    fields: bearer({
      label: 'Access token',
      placeholder: 'glpat-xxxxxxxxxxxxxxxxxxxx',
      starts: {
        with: ['glpat-', 'glptt-', 'gldt-', 'glrt-'],
        say: 'A GitLab token starts with glpat-. Check this one.',
      },
    }),
  },
  {
    id: 'git.bitbucket',
    title: 'Bitbucket app password',
    description: 'A user name and an app password.',
    category: 'source-control',
    type: 'core.basic/v1',
    keywords: ['bitbucket', 'git'],
    groups: LOGIN_GROUP,
    fields: login({ label: 'Username' }, { label: 'App password' }),
  },
  {
    id: 'git.https',
    title: 'Git over HTTPS',
    description: 'A user name and a token or password for a Git server.',
    category: 'source-control',
    type: 'core.basic/v1',
    keywords: ['git', 'https', 'clone', 'remote'],
    groups: LOGIN_GROUP,
    fields: login({}, { label: 'Token or password' }),
  },
  {
    id: 'ssh.key',
    title: 'SSH private key',
    description: 'An OpenSSH private key.',
    category: 'ssh',
    type: 'core.ssh-key/v1',
    keywords: ['ssh', 'key', 'openssh', 'id_ed25519', 'id_rsa', 'pem'],
    fields: {
      private_key: {
        help: 'The whole key file, from its BEGIN line. A key with a passphrase has to be decrypted first.',
      },
    },
  },
  {
    id: 'ssh.cert',
    title: 'SSH certificate',
    description: 'A signed OpenSSH certificate and its private key.',
    category: 'ssh',
    type: 'core.ssh-cert/v1',
    keywords: ['ssh', 'certificate', 'openssh', 'cert', 'ca'],
    groups: [
      { name: 'certificate', title: 'Certificate' },
      { name: 'key', title: 'Private key' },
    ],
    fields: {
      certificate: {
        group: 'certificate',
        help: 'The one line of the -cert.pub file, made by ssh-keygen -s.',
      },
      private_key: { group: 'key', help: 'The key the certificate was made for.' },
    },
  },
  {
    id: 'ssh.password',
    title: 'SSH password',
    description: 'A user name and password for an SSH server.',
    category: 'ssh',
    type: 'core.basic/v1',
    keywords: ['ssh', 'password', 'login', 'sftp'],
    groups: LOGIN_GROUP,
    fields: login({ label: 'User' }),
  },
  {
    id: 'generic.login',
    title: 'Username and password',
    description: 'A login for any service.',
    category: 'login',
    type: 'core.basic/v1',
    keywords: ['login', 'password', 'user', 'account', 'basic'],
    groups: LOGIN_GROUP,
    fields: login(),
  },
  {
    id: 'generic.basic',
    title: 'Basic auth',
    description: 'A login sent as an HTTP Basic header.',
    category: 'login',
    type: 'core.basic/v1',
    keywords: ['basic', 'http', 'authorization', 'login'],
    groups: LOGIN_GROUP,
    fields: login(),
  },
  {
    id: 'generic.api-key',
    title: 'API key',
    description: 'A secret string an API accepts.',
    category: 'token',
    type: 'core.bearer/v1',
    keywords: ['api', 'key', 'secret', 'token'],
    fields: bearer({ label: 'API key', help: 'The plugin decides how it is sent.' }),
  },
  {
    id: 'generic.bearer',
    title: 'Bearer token',
    description: 'A token sent as an HTTP Authorization: Bearer header.',
    category: 'token',
    type: 'core.bearer/v1',
    keywords: ['bearer', 'token', 'http', 'jwt', 'authorization'],
    fields: bearer({ help: 'Not necessarily a JWT. ' + TOKEN_HELP }),
  },
  {
    id: 'generic.oauth-client',
    title: 'OAuth client',
    description: 'A client ID and a client secret.',
    category: 'token',
    type: 'core.basic/v1',
    keywords: ['oauth', 'client', 'id', 'secret', 'application'],
    tile: { icon: 'globe', tone: 'pink' },
    groups: [{ name: 'client', title: 'Client' }],
    fields: {
      username: { group: 'client', label: 'Client ID' },
      password: { group: 'client', label: 'Client secret' },
    },
  },
  {
    id: 'generic.oauth-tokens',
    title: 'OAuth tokens',
    description: 'An access token, a refresh token and the token type.',
    category: 'token',
    type: 'core.oauth-token-set/v1',
    keywords: ['oauth', 'access token', 'refresh token', 'openid'],
    fields: {
      refresh_token: { help: 'Lets Omniview ask for a new access token. You may leave it empty.' },
    },
  },
  {
    id: 'generic.tls',
    title: 'TLS certificate and key',
    description: 'A certificate chain and its private key.',
    category: 'certificate',
    type: 'core.x509/v1',
    keywords: ['tls', 'ssl', 'x509', 'x.509', 'certificate', 'pem', 'mtls', 'client certificate'],
    groups: [
      { name: 'certificate', title: 'Certificate' },
      { name: 'key', title: 'Private key' },
    ],
    fields: {
      certificate_chain: {
        group: 'certificate',
        help: 'PEM, the certificate first. Paste a .crt or .pem file.',
      },
      private_key: {
        group: 'key',
        help: 'PEM, for the first certificate. Paste a .key or .pem file.',
      },
    },
  },
  {
    id: 'generic.secret',
    title: 'Secret value',
    description: 'A secret with no structure.',
    category: 'other',
    type: 'core.opaque/v1',
    keywords: ['secret', 'value', 'opaque', 'password', 'key'],
    fields: { value: { help: 'Only a plugin that asks for an opaque value can use it.' } },
  },
  {
    id: 'generic.env',
    title: 'Environment variable',
    description: "A secret for a variable of a program's environment.",
    category: 'other',
    type: 'core.opaque/v1',
    keywords: ['env', 'environment', 'variable', 'export', 'dotenv'],
    tile: { icon: 'code', tone: 'neutral' },
    name: {
      label: 'Variable name',
      placeholder: 'API_TOKEN',
      help: 'The name the program reads it by.',
    },
    fields: { value: { label: 'Value' } },
  },
];

/** The kind with this id. */
export const kindOf = (id: string): Kind | undefined => KINDS.find((kind) => kind.id === id);

/** The tile of a kind: its own, else its category's. */
export function tileOfKind(kind: Kind): KindTile {
  return (
    kind.tile ??
    CATEGORIES.find((category) => category.id === kind.category)?.tile ?? {
      icon: 'key-round',
      tone: 'neutral',
    }
  );
}
