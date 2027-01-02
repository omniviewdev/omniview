import { Icon, Stack, type IconName } from '@omniviewdev/kit';

/** The default: 16 px, in the text colour of its context. */
export const Default = () => <Icon name="refresh" />;

/** A live operation beside an observation that draws attention just once. The control supplies the words. */
export const Activity = () => (
  <Stack direction="row" gap={8}>
    <Icon name="loader-circle" motion="spin" />
    <Icon name="bell" motion="pulse" />
  </Stack>
);

/** The 12 px size, for a sort arrow, a chevron beside text or a path separator. */
export const Small = () => <Icon name="chevron-down" size={12} />;

/** The 20 px size, the glyph of a toolbar button's 30 px face. */
export const Large = () => <Icon name="plus" size={20} />;

/** A glyph that keeps a paint of its own: the chevron grey is pinned to a theme role, whatever colour the text around it has. */
export const PinnedChevron = () => <Icon name="chevron-right" />;

/** The four status glyphs: a solid disc or triangle in the status colour of the theme, with a contrasting mark. */
export const Status = () => (
  <Stack direction="row" gap={8}>
    <Icon name="status-success" />
    <Icon name="status-warning" />
    <Icon name="status-error" />
    <Icon name="status-info" />
  </Stack>
);

// Every glyph of the registry, for review: the test of this file fails when the registry and this list differ.
const ALL: readonly IconName[] = [
  'activity',
  'archive',
  'arrow-down',
  'arrow-down-to-line',
  'arrow-left',
  'arrow-left-right',
  'arrow-right',
  'arrow-up',
  'arrow-up-from-line',
  'arrow-up-wide-narrow',
  'badge-check',
  'ban',
  'beaker',
  'bell',
  'bell-off',
  'blocks',
  'bookmark',
  'box',
  'boxes',
  'braces',
  'brick-wall',
  'bug',
  'building-2',
  'cable',
  'calendar-clock',
  'camera',
  'case-sensitive',
  'chart-column',
  'check',
  'check-check',
  'chevron-down',
  'chevron-right',
  'chevron-up',
  'circle',
  'circle-check',
  'circle-dashed',
  'circle-dashed-check',
  'circle-dot',
  'circle-half',
  'circle-help',
  'circle-minus',
  'clipboard-check',
  'clock',
  'close',
  'cloud',
  'cloud-download',
  'cloud-lightning',
  'cloud-off',
  'code',
  'columns',
  'compass',
  'container',
  'copy',
  'corner-up-right',
  'cpu',
  'database',
  'dot',
  'download',
  'ellipsis',
  'eraser',
  'ethernet-port',
  'external-link',
  'eye',
  'eye-off',
  'file-code',
  'file-cog',
  'file-diff',
  'file-json',
  'file-text',
  'filter-x',
  'fingerprint',
  'flask-conical',
  'folder',
  'folder-plus',
  'folder-tree',
  'gauge',
  'git-branch',
  'git-compare',
  'globe',
  'grid-2x2',
  'grip-vertical',
  'hard-drive',
  'hard-drive-download',
  'heading',
  'heart-pulse',
  'history',
  'hourglass',
  'house',
  'image',
  'inbox',
  'info',
  'key-round',
  'landmark',
  'layers',
  'layout-dashboard',
  'layout-grid',
  'layout-list',
  'layout-template',
  'lightbulb',
  'link',
  'list',
  'list-checks',
  'list-filter',
  'list-ordered',
  'loader',
  'loader-circle',
  'lock',
  'log-in',
  'map-pin',
  'map-pinned',
  'memory-stick',
  'message-square',
  'minus',
  'mouse-pointer-click',
  'network',
  'octagon-x',
  'package',
  'paintbrush',
  'panel-bottom',
  'panel-left',
  'panel-right-open',
  'paste',
  'pause',
  'pencil',
  'pin',
  'play',
  'plug',
  'plus',
  'power',
  'power-off',
  'puzzle',
  'radar',
  'refresh',
  'regex',
  'repeat',
  'replace',
  'rocket',
  'rotate-ccw',
  'rotate-cw',
  'route',
  'ruler',
  'scale',
  'scaling',
  'scroll-text',
  'search',
  'search-x',
  'select-all',
  'server',
  'server-cog',
  'settings',
  'settings-2',
  'share-2',
  'shield',
  'shield-alert',
  'shield-check',
  'shield-half',
  'shield-off',
  'ship',
  'signature',
  'sliders-horizontal',
  'split',
  'square',
  'square-stack',
  'square-terminal',
  'star',
  'star-filled',
  'status-error',
  'status-info',
  'status-success',
  'status-warning',
  'table',
  'tag',
  'tags',
  'target',
  'timer',
  'trash',
  'triangle-alert',
  'type',
  'umbrella',
  'undo',
  'unlink',
  'unplug',
  'user',
  'users',
  'waypoints',
  'webhook',
  'whole-word',
  'workflow',
  'wrap-text',
  'wrench',
  'zap',
];

// Six to a row: eight 20 px glyphs and their gaps (216 px) are wider than the stage of one example (200 px) and would stand outside its border.
const ROW = 6;
const rows = (names: readonly IconName[]): IconName[][] =>
  Array.from({ length: Math.ceil(names.length / ROW) }, (_row, index) =>
    names.slice(index * ROW, (index + 1) * ROW),
  );

/** Every glyph of the registry, at all three sizes. */
export const AllGlyphs = () => (
  <Stack gap={12}>
    <Stack gap={8}>
      {rows(ALL).map((row) => (
        <Stack key={row.join()} direction="row" gap={8} align="center">
          {row.map((name) => (
            <Icon key={name} name={name} />
          ))}
        </Stack>
      ))}
    </Stack>
    <Stack gap={8}>
      {rows(ALL).map((row) => (
        <Stack key={row.join()} direction="row" gap={8} align="center">
          {row.map((name) => (
            <Icon key={name} name={name} size={20} />
          ))}
        </Stack>
      ))}
    </Stack>
    <Stack gap={8}>
      {rows(ALL).map((row) => (
        <Stack key={row.join()} direction="row" gap={8} align="center">
          {row.map((name) => (
            <Icon key={name} name={name} size={12} />
          ))}
        </Stack>
      ))}
    </Stack>
  </Stack>
);
