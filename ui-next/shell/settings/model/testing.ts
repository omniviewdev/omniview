import type { AgentAccessRow } from './agentAccess';
import type { RecordedConnection, RecordedState } from './recordedConnections';
import type { SettingsSession } from './session';
import type { HostCategory, HostCommit, HostOption, HostSetting, HostSettingType, HostSnapshot, HostValidation, SettingsChange, SettingsClient, SettingsPlugin, SettingsRequest, SettingsWindowClient } from './types';

// Test support only: nothing in the model imports this file. A host snapshot built as plain data, with the host's own categories as the Go side declares them today (`internal/settings/{general,appearance,terminal,
// editor,developer,telemetry,keymap}.go` and `placement.go`: ids, types, labels, descriptions, groups, order, display, units, options and defaults; `internal/settings/fixture_categories_next_test.go` keeps the copy true), and a client that answers from memory, the way the host's settings service does (`backend/pkg/settings/service.go`).

type Extra = Partial<Omit<HostSetting, 'id' | 'type' | 'label' | 'description' | 'default' | 'value'>>;

const opts = (...pairs: ReadonlyArray<readonly [string, string]>): readonly HostOption[] => pairs.map(([value, label]) => ({ value, label, description: '' }));

/** One declared setting, as the host sends it in a snapshot: its value is its default until a test says otherwise, and a sensitive one has neither (the host blanks both). */
export function setting(id: string, type: HostSettingType, label: string, description: string, fallback: unknown, extra: Extra = {}): HostSetting {
  const sensitive = extra.sensitive === true || type === 'password';
  return {
    id,
    type,
    label,
    description,
    value: sensitive ? null : fallback,
    default: sensitive ? null : fallback,
    options: sensitive ? [] : (extra.options ?? []),
    fileSelection: sensitive ? null : (extra.fileSelection ?? null),
    sensitive,
    devOnly: false,
    requiresRestart: false,
    pendingRestart: false,
    ...extra,
  };
}

export function category(id: string, label: string, description: string, icon: string, settings: readonly HostSetting[], meta: Pick<HostCategory, 'parent' | 'order' | 'keywords' | 'groups' | 'page' | 'pageOnly'> = {}): HostCategory {
  return { id, label, description, icon, settings: Object.fromEntries(settings.map((entry) => [entry.id, entry])), ...meta };
}

/** What the store of recorded connections holds when the host has been read: the connections a person chose are recorded (the mode is `chosen`, which is how recording was before it had one), the history is on and the notice was shown. */
export function recordedState(chosen: readonly RecordedConnection[] = [], rest: Partial<RecordedState> = {}): RecordedState {
  return { phase: 'ready', mode: 'chosen', chosen, excluded: [], on: true, noticed: true, weakLinks: false, ...rest };
}

const file = { enabled: true, allowFolders: false, multiple: false, extensions: [] as readonly string[], relative: false };

export const GENERAL = category('general', 'General', 'General settings for the application', 'LuSettings2', [
  setting('language', 'text', 'Language', 'The language of the interface.', 'en', { options: opts(['en', 'English'], ['es', 'Spanish']), group: 'language-region', order: 1 }),
  setting('restoreSession', 'toggle', 'Reopen tabs on launch', 'Bring back the tabs you had open when the app starts. When off, the app starts with no tab open.', true, { group: 'startup', order: 2 }),
  setting('update_mode', 'text', 'Update mode', 'Automatic downloads updates in the background and asks to restart. Check only tells you when an update is available. Manual checks only when you ask.', 'check_only', { options: [{ value: 'automatic', label: 'Automatic', description: 'Download updates in the background and ask to restart' }, { value: 'check_only', label: 'Check only', description: 'Tell you when an update is available. Nothing is downloaded until you ask.' }, { value: 'manual', label: 'Manual', description: 'Check only when you ask' }], group: 'updates', order: 3, display: 'radio' }),
  setting('check_interval_hours', 'integer', 'Check every', 'How often the background check looks for an update. It does not apply in Manual mode.', 6, { group: 'updates', order: 4, unit: 'h', min: 1, max: 168, enabledWhen: { setting: 'update_mode', notEquals: 'manual' }, disabledReason: 'Choose Automatic or Check only to check in the background.' }),
], { order: 30, groups: [{ id: 'language-region', label: 'Language & Region', order: 1 }, { id: 'startup', label: 'Startup', order: 2 }, { id: 'updates', label: 'Updates', order: 3 }] });


export const APPEARANCE = category('appearance', 'Appearance', 'Customize the look and feel of the application', 'LuPaintbrush', [
  setting('themeMode', 'text', 'Theme mode', 'Use one theme, or switch between a dark and a light theme with the system appearance.', 'fixed', { options: opts(['fixed', 'Fixed'], ['system', 'Follow system']), group: 'theme', order: 1, display: 'segmented' }),
  setting('theme', 'text', 'Color theme', 'The color theme for the application UI', 'void', { group: 'theme', order: 2, editor: 'host:theme-picker', visibleWhen: { setting: 'themeMode', notEquals: 'system' } }),
  setting('themeDark', 'text', 'Dark theme', 'Used while the system appearance is dark.', 'void', { group: 'theme', order: 3, editor: 'host:theme-picker', visibleWhen: { setting: 'themeMode', equals: 'system' } }),
  setting('themeLight', 'text', 'Light theme', 'Used while the system appearance is light.', 'light', { group: 'theme', order: 4, editor: 'host:theme-picker', visibleWhen: { setting: 'themeMode', equals: 'system' } }),
  setting('density', 'text', 'Density', 'Choose comfortable spacing or a compact layout.', 'comfortable', { options: opts(['comfortable', 'Comfortable'], ['compact', 'Compact']), group: 'layout-text', order: 5, display: 'segmented' }),
  setting('textSize', 'text', 'Text size', 'Scale interface, terminal and code editor text independently of density.', '100', { options: opts(['80', '80%'], ['90', '90%'], ['100', '100%'], ['110', '110%'], ['125', '125%']), group: 'layout-text', order: 6, display: 'segmented' }),
  setting('tabLabels', 'text', 'Tab labels', 'How much of a tab\'s name its tab shows: the full title, the name of the resource without its kind, or the icon alone. A tab\'s tooltip always says the full name.', 'full', { options: opts(['full', 'Full'], ['short', 'Short'], ['icon', 'Icon only']), group: 'layout-text', order: 7, display: 'segmented' }),
  setting('windowMaterial', 'text', 'Window material', 'Whether the window is solid or lets the desktop show through. The four opacity settings below apply only when it is not Opaque.', 'opaque', { options: opts(['opaque', 'Opaque'], ['translucent', 'Translucent'], ['glass', 'Liquid Glass']), group: 'window-material', order: 8 }),
  setting('glassStyle', 'text', 'Glass style', 'How much of the desktop shows through Liquid Glass.', 'regular', { options: opts(['regular', 'Regular'], ['clear', 'Clear']), group: 'window-material', order: 9, display: 'segmented', visibleWhen: { setting: 'windowMaterial', equals: 'glass' } }),
  setting('chromeOpacity', 'integer', 'Window frame opacity', 'How solid the window frame is: top bar, rail, status bar, gaps, and the title strips of Settings and reports. 0 shows the desktop through it.', 62, { group: 'opacity', order: 10, display: 'slider', unit: '%', min: 0, max: 100, enabledWhen: { setting: 'windowMaterial', in: ['translucent', 'glass'] }, disabledReason: 'Requires a translucent material.' }),
  setting('contentOpacity', 'integer', 'Sidebar and page opacity', 'How solid the sidebar, page, inspector and bottom panel are. The window frame lies under them, so the desktop shows only if both are see-through.', 94, { group: 'opacity', order: 11, display: 'slider', unit: '%', min: 0, max: 100, enabledWhen: { setting: 'windowMaterial', in: ['translucent', 'glass'] }, disabledReason: 'Requires a translucent material.' }),
  setting('menuOpacity', 'integer', 'Menu and picker opacity', 'How solid menus, pickers and the filter panel are. 0 shows what is behind them, 100 is solid.', 90, { group: 'opacity', order: 12, display: 'slider', unit: '%', min: 0, max: 100, enabledWhen: { setting: 'windowMaterial', in: ['translucent', 'glass'] }, disabledReason: 'Requires a translucent material.' }),
  setting('sheetOpacity', 'integer', 'Dialog and sheet opacity', 'How solid dialogs, sheets, popovers, hover cards, the command palette and the Settings window are. 0 shows what is behind them, 100 is solid.', 96, { group: 'opacity', order: 13, display: 'slider', unit: '%', min: 0, max: 100, enabledWhen: { setting: 'windowMaterial', in: ['translucent', 'glass'] }, disabledReason: 'Requires a translucent material.' }),
  setting('motion', 'text', 'Motion', 'Follow the system accessibility preference or choose animation behavior.', 'system', { options: opts(['system', 'Follow system'], ['normal', 'Normal'], ['reduced', 'Reduced']), group: 'accessibility', order: 14 }),
  setting('reduceTransparency', 'toggle', 'Reduce transparency', 'Draw every surface of the window solid, whatever its material and opacity settings say. Those choices are kept for when this is off.', false, { group: 'accessibility', order: 15 }),
], { order: 10, groups: [{ id: 'theme', label: 'Theme', order: 1 }, { id: 'layout-text', label: 'Layout & Text', order: 2 }, { id: 'window-material', label: 'Window Material', order: 3 }, { id: 'opacity', label: 'Opacity', parent: 'window-material', order: 1 }, { id: 'accessibility', label: 'Accessibility', order: 4 }] });

export const TERMINAL = category('terminal', 'Terminal', 'Customize the behavior of the terminal', 'LuSquareTerminal', [
  setting('defaultShell', 'text', 'Startup shell', 'The default shell to use when opening a terminal', '/bin/zsh', { group: 'shell', order: 1 }),
  setting('remoteShells', 'text', 'Remote shells', 'The shells to try, in order, when a terminal opens inside a resource such as a container. The first one the resource has starts, and sh is tried last. Names or absolute paths, separated by spaces.', 'bash zsh ash sh', { group: 'shell', order: 2 }),
  setting('shellIntegration', 'toggle', 'Shell integration', 'Let the shell tell the terminal where each command starts and ends, and in which directory. Applies to terminals opened after the change; the shell\'s startup files are never edited.', true, { group: 'shell', order: 3 }),
  setting('nativeApplication', 'text', 'External terminal app', 'macOS application for a fresh external resource shell. Built-in terminals are unchanged.', 'terminal', { group: 'shell', order: 4, editor: 'host:native-terminal' }),
  setting('theme', 'text', 'Color scheme', 'The color theme for the terminal', 'application', { options: opts(['application', 'Application'], ['dracula', 'Dracula'], ['solarized-dark', 'Solarized Dark'], ['solarized-light', 'Solarized Light'], ['one-dark-pro', 'One Dark Pro'], ['monokai', 'Monokai'], ['nord', 'Nord'], ['gruvbox-dark', 'Gruvbox Dark'], ['tokyo-night', 'Tokyo Night'], ['catppuccin-mocha', 'Catppuccin Mocha'], ['github-dark', 'GitHub Dark'], ['github-light', 'GitHub Light'], ['material-dark', 'Material Dark'], ['cobalt2', 'Cobalt2'], ['ayu-dark', 'Ayu Dark'], ['synthwave-84', 'Synthwave \'84'], ['rose-pine', 'Rose Pine'], ['kanagawa', 'Kanagawa'], ['everforest-dark', 'Everforest Dark'], ['one-light', 'One Light']), group: 'appearance', order: 5 }),
  setting('fontFamily', 'text', 'Font', 'Font names for the terminal, separated by commas, tried in order before the theme\'s monospace face. Empty uses the theme\'s face.', '', { group: 'appearance', order: 6, display: 'mono' }),
  setting('fontSize', 'integer', 'Font size', 'The size of the font in the terminal, in pixels, from 6 to 72.', 12, { group: 'appearance', order: 7, unit: 'px' }),
  setting('lineHeight', 'float', 'Line height', 'The height of a row as a multiple of the font size, from 1 to 2. A row is never shorter than the font\'s own line height.', 1.5, { group: 'appearance', order: 8 }),
  setting('cursorStyle', 'text', 'Cursor style', 'The style of the cursor in the terminal', 'block', { options: opts(['block', 'Block'], ['underline', 'Underline'], ['bar', 'Bar']), group: 'cursor', order: 9, display: 'segmented' }),
  setting('blinkingCursor', 'toggle', 'Blinking cursor', 'Whether the cursor blinks in the new terminal. A blinking cursor keeps a timer running while the terminal has the focus, so it is off unless you turn it on.', false, { group: 'cursor', order: 10 }),
  setting('cursorBlink', 'toggle', 'Cursor blink', 'Whether the cursor should blink in the terminal', true, { group: 'cursor', order: 11, deprecated: 'Superseded by Blinking cursor.' }),
  setting('scrollback', 'integer', 'Scrollback lines', 'Lines the terminal keeps above the screen, from 0 to 100000. A larger value uses more memory for each terminal.', 5000, { group: 'behavior', order: 12 }),
  setting('copyOnSelect', 'toggle', 'Copy on select', 'Copy the selected text to the clipboard when you finish selecting it with the mouse.', false, { group: 'behavior', order: 13 }),
  setting('multiLinePasteWarning', 'text', 'Warn on multi-line paste', 'Ask before pasting text of more than one line. Automatic asks only when the program has not asked for bracketed paste.', 'auto', { options: opts(['auto', 'Automatic'], ['always', 'Always ask'], ['never', 'Never ask']), group: 'behavior', order: 14 }),
  setting('macOptionIsMeta', 'text', 'Use Option as Meta', 'Whether the Option key acts as Meta (Alt+B moves back a word) instead of typing a character. Automatic turns it on for the US and US International layouts.', 'auto', { options: opts(['auto', 'Automatic'], ['on', 'On'], ['off', 'Off']), group: 'behavior', order: 15 }),
  setting('bell', 'text', 'Bell', 'What the terminal does when a program rings the bell. The terminal never makes a sound.', 'visual', { options: opts(['off', 'Off'], ['visual', 'Visual']), group: 'behavior', order: 16 }),
  setting('confirmOnExit', 'toggle', 'Confirm closing running sessions', 'Ask before closing a terminal that has a program running in it. When off, closing a terminal ends its program at once.', true, { group: 'behavior', order: 17 }),
  setting('wordSeparators', 'text', 'Word separators', 'The characters that end a word when you double-click in the terminal to select it.', ' ()[]{}\',"`', { group: 'behavior', order: 18, display: 'mono' }),
  setting('gpuAcceleration', 'text', 'GPU rendering', 'Whether the terminal draws with the GPU. Automatic uses it while the terminal is shown and falls back to the slower renderer if it fails.', 'auto', { options: opts(['auto', 'Automatic'], ['on', 'On'], ['off', 'Off']), group: 'performance', order: 19 }),
], { order: 50, groups: [{ id: 'shell', label: 'Shell', order: 1 }, { id: 'appearance', label: 'Appearance', order: 2 }, { id: 'cursor', label: 'Cursor', order: 3 }, { id: 'behavior', label: 'Behavior', order: 4 }, { id: 'performance', label: 'Performance', order: 5 }] });

export const EDITOR = category('editor', 'Editor', 'Change settings within the code editor', 'LuCode', [
  setting('theme', 'text', 'Color scheme', 'The color scheme of the code editor.', 'application', { options: opts(['application', 'Application'], ['brilliance-black', 'Brilliance Black'], ['github-dark', 'GitHub Dark']), group: 'appearance', order: 1 }),
  setting('fontSize', 'integer', 'Font size', 'The size of the editor font, in pixels.', 11, { group: 'font', order: 2, unit: 'px' }),
  setting('fontWeight', 'text', 'Font weight', 'The weight of the editor font, such as normal, bold or 500.', 'normal', { group: 'font', order: 3 }),
  setting('lineHeight', 'integer', 'Line height', 'The height of a line of code.', 1, { group: 'font', order: 4 }),
  setting('formatOnPaste', 'toggle', 'Format on paste', 'Format pasted code as it goes in.', false, { group: 'code-editing', order: 5 }),
  setting('formatOnType', 'toggle', 'Format on type', 'Format a line as you type it.', false, { group: 'code-editing', order: 6 }),
  setting('lineNumbers', 'text', 'Line numbers', 'How line numbers are drawn in the gutter.', 'on', { options: opts(['on', 'On'], ['off', 'Off'], ['relative', 'Relative'], ['interval', 'Interval']), group: 'gutter', order: 7 }),
  setting('lineNumbersMinChars', 'integer', 'Line number width', 'The fewest digits the gutter reserves room for.', 5, { group: 'gutter', order: 8 }),
  setting('folding', 'toggle', 'Code folding', 'Collapse and expand blocks of code from the gutter.', true, { group: 'gutter', order: 9 }),
  setting('foldingHighlight', 'toggle', 'Highlight folded regions', 'Shade the lines of a collapsed block so it stands out.', true, { group: 'gutter', order: 10, enabledWhen: { setting: 'folding' } }),
  setting('minimapEnabled', 'toggle', 'Show minimap', 'Draw a small overview of the file beside the code.', true, { group: 'minimap', order: 11 }),
  setting('minimapSide', 'text', 'Side', 'Which side of the editor holds the minimap.', 'right', { options: opts(['right', 'Right'], ['left', 'Left']), group: 'minimap', order: 12, display: 'segmented', enabledWhen: { setting: 'minimapEnabled' } }),
  setting('minimapSize', 'text', 'Size', 'How the minimap is sized against the file.', 'actual', { options: opts(['actual', 'Actual'], ['proportional', 'Proportional'], ['fill', 'Fill'], ['fit', 'Fit']), group: 'minimap', order: 13, enabledWhen: { setting: 'minimapEnabled' } }),
  setting('minimapScale', 'integer', 'Scale', 'Size of the minimap text relative to the editor.', 1, { group: 'minimap', order: 14, enabledWhen: { setting: 'minimapEnabled' } }),
  setting('minimapShowSlider', 'text', 'Show slider', 'When the slider that marks the visible part shows.', 'mouseover', { options: opts(['mouseover', 'Mouseover'], ['always', 'Always']), group: 'minimap', order: 15, display: 'segmented', enabledWhen: { setting: 'minimapEnabled' } }),
], { order: 40, groups: [{ id: 'appearance', label: 'Appearance', order: 1 }, { id: 'font', label: 'Font', order: 2 }, { id: 'code-editing', label: 'Code Editing', order: 3 }, { id: 'gutter', label: 'Gutter', order: 4 }, { id: 'minimap', label: 'Minimap', order: 5 }] });

export const DEVELOPER = category('developer', 'Advanced', 'Settings for developing or writing plugins within Omniview', 'LuBeaker', [
  setting('show_feature_channels', 'toggle', 'Show feature channels', 'List feature branch release channels for the app and plugins.', false, { group: 'general', order: 1 }),
  setting('ui_inspection_enabled', 'toggle', 'Web inspector', 'Inspect this app from Safari Develop after restarting. Captures can expose sensitive application data.', false, { requiresRestart: true, group: 'diagnostics', order: 2 }),
  setting('pprof_enabled', 'toggle', 'Host profiling', 'Enable unauthenticated profiling on 127.0.0.1 after restarting Omniview. Captures can expose sensitive process data. Do not forward this endpoint.', false, { requiresRestart: true, group: 'profiling', order: 3 }),
  setting('plugin_pprof_enabled', 'toggle', 'Plugin profiling', 'Enable unauthenticated plugin profiling on 127.0.0.1 after restarting Omniview. Captures can expose sensitive process data. Do not forward these endpoints.', false, { requiresRestart: true, group: 'profiling', order: 4 }),
  setting('pprof_port', 'integer', 'Profiling port', 'Local pprof port after restarting Omniview. Use 0 to select an available port.', 6060, { requiresRestart: true, group: 'profiling', order: 5, enabledWhen: { any: [{ setting: 'pprof_enabled' }, { setting: 'plugin_pprof_enabled' }] }, disabledReason: 'Turn on host or plugin profiling to set a port.' }),
  setting('registry_url', 'text', 'Registry URL', 'Base URL for the plugin registry API. Change this to point to a staging or self-hosted instance.', 'https://mkt.omniview.dev', { group: 'marketplace', order: 6 }),
  setting('registry_public_key', 'text', 'Signing key', 'Hex-encoded Ed25519 public key used to verify plugin artifacts. Leave empty to use the built-in key; set it when the registry URL points to a staging or self-hosted instance that signs with its own key.', '', { group: 'marketplace', order: 7, display: 'mono', advanced: true }),
  setting('gopath', 'text', 'Go', 'Path to the Go executable.', '', { fileSelection: file, group: 'toolchain', order: 8 }),
  setting('pnpmpath', 'text', 'pnpm', 'PNPM binary for standalone plugin development. Named workspaces require their owned launcher; select native pnpm with OMNIVIEW_PNPM_EXECUTABLE when starting the workspace instead.', '', { fileSelection: file, group: 'toolchain', order: 9 }),
  setting('nodepath', 'text', 'Node', 'Path to the Node executable.', '', { fileSelection: file, group: 'toolchain', order: 10 }),
], { order: 90, groups: [{ id: 'general', label: 'General', order: 1 }, { id: 'diagnostics', label: 'Diagnostics', order: 2 }, { id: 'profiling', label: 'Profiling', order: 3 }, { id: 'marketplace', label: 'Marketplace', order: 4 }, { id: 'toolchain', label: 'Toolchain Paths', order: 5 }] });

export const TELEMETRY = category('telemetry', 'Privacy & Diagnostics', 'Choose what Omniview shares to help find crashes, errors and slow spots', 'LuActivity', [
  setting('level', 'text', 'What Omniview shares', 'Omniview records diagnostics on this computer and shares only what you choose here. Your organization\'s policy can lower this.', 'local', { options: [{ value: 'off', label: 'Off', description: 'Don\'t record diagnostics.' }, { value: 'local', label: 'This computer only', description: 'Record diagnostics on this computer and share nothing.' }, { value: 'crash', label: 'Crash reports', description: 'Share crash reports.' }, { value: 'error', label: 'Crashes and errors', description: 'Share crash reports and errors.' }, { value: 'all', label: 'Crashes, errors and performance', description: 'Share crash reports, errors and performance data.' }], group: 'sharing', order: 1 }),
  setting('crash_auto_send', 'toggle', 'Send crash reports without asking', 'Send a short crash summary after a crash, with no prompt. Applies when Omniview shares crash reports or more. At most one report an hour and five a day are sent, and the crash text is never included.', false, { group: 'sharing', order: 2, enabledWhen: { setting: 'level', in: ['crash', 'error', 'all'] }, disabledReason: 'Share crash reports to send them automatically.', advanced: true }),
  setting('profiling', 'toggle', 'Continuous profiling', 'Allow CPU and memory profiles when Omniview shares performance data.', false, { group: 'sharing', order: 3, enabledWhen: { setting: 'level', equals: 'all' }, disabledReason: 'Share performance data to allow profiling.', advanced: true }),
  setting('endpoint', 'text', 'OTLP endpoint', 'Your own OTLP HTTP endpoint (for example localhost:4318). Traces, metrics and logs go to its standard paths when the level is set to share performance data.', '', { group: 'export', order: 4, advanced: true }),
  setting('endpoint_header', 'password', 'Auth header', 'One HTTP header sent to your endpoint, written as Name: value (for example Authorization: Bearer token).', '', { sensitive: true, group: 'export', order: 5, advanced: true }),
  setting('deployment_tag', 'text', 'Deployment tag', 'A label for this installation, sent only to your own endpoint. Up to 32 lower-case letters, digits and hyphens. Changes require restart.', '', { requiresRestart: true, group: 'export', order: 6, advanced: true }),
], { order: 80, groups: [{ id: 'sharing', label: 'Data Sharing', order: 1 }, { id: 'export', label: 'Export Endpoint', collapsed: true, order: 2 }] });

/** The Keyboard page's category: one text setting, the document the page edits itself (`internal/settings/keymap.go`). */
export const NOTIFICATIONS = category('notifications', 'Notifications', 'How the app tells you things', 'LuBell', [
  setting('toastDuration', 'integer', 'Notification duration', 'How long a notice stays on screen before it closes by itself. Failures and notices that ask for a decision stay until you close them.', 8, { group: 'toasts', order: 1, unit: 's', min: 2, max: 60 }),
], { parent: 'general', order: 10, groups: [{ id: 'toasts', label: 'Toasts', order: 1 }] });

export const NETWORK = category('network', 'Network & Proxy', 'How the app reaches the network', 'LuNetwork', [
  setting('proxyMode', 'text', 'Proxy', 'The proxy the app\'s own requests go through (marketplace, updates, telemetry export). Chart icons use their own connection and are not affected. System follows the HTTP_PROXY, HTTPS_PROXY and NO_PROXY variables the app was started with. Plugins make their own connections and are not affected. Connections already open keep their route until they close.', 'system', { options: [{ value: 'none', label: 'None', description: 'Connect directly' }, { value: 'system', label: 'System', description: 'Use the proxy environment variables' }, { value: 'manual', label: 'Manual', description: 'Use the proxy entered below' }], group: 'proxy', order: 1, display: 'radio' }),
  setting('proxyUrl', 'text', 'Proxy URL', 'The address of the proxy, such as http://proxy.example.com:3128. http, https, socks5 and socks5h are accepted. A proxy that asks for a password needs the System setting; no password is kept here. Requests fail while this is empty or not valid.', '', { group: 'proxy', order: 2, display: 'mono', visibleWhen: { setting: 'proxyMode', equals: 'manual' } }),
  setting('noProxy', 'text', 'Bypass proxy for', 'Host names, domains, addresses and networks, separated by commas, that are reached directly, such as internal.example.com, .corp.example.com, 10.0.0.0/8. Local addresses are always reached directly.', '', { group: 'proxy', order: 3, display: 'mono', visibleWhen: { setting: 'proxyMode', equals: 'manual' } }),
  setting('caFiles', 'text', 'Extra CA certificates', 'PEM files of certificate authorities to trust in addition to the system\'s. Certificates are always checked; this only adds authorities, such as your company\'s.', [], { group: 'certificates', order: 4, requiresRestart: true, fileSelection: { enabled: true, allowFolders: false, multiple: true, extensions: ['pem', 'crt', 'cer'], relative: false } }),
], { parent: 'general', order: 20, groups: [{ id: 'proxy', label: 'HTTP Proxy', order: 1 }, { id: 'certificates', label: 'Certificates', order: 2 }] });

export const KEYMAP = category('keymap', 'Keymap', '', 'LuKeyboard', [
  setting('bindings', 'text', 'Keyboard bindings', '', '{"version":2,"revision":0,"active":"omniview","schemes":[]}', { order: 1, editor: 'host:keymap' }),
], { order: 20 });

/** One connection of an invented plugin as the host's policy list says it: open, with nothing saved about it. */
export function agentRow(overrides: Partial<AgentAccessRow> = {}): AgentAccessRow {
  return {
    pluginID: 'acme', pluginName: 'Acme', ownerID: '', ownerName: '', connectionID: 'east', connectionName: 'East', access: '', effectiveAccess: true, preset: '', effectivePreset: 'read-only',
    inheritedFrom: [], inheritedReason: '', inheritedBlockedBy: [], inheritedUnmatched: [], blockAlsoBlocks: [], blockSavedFor: [], noneSavedFor: [], blockedFrom: '', noneFrom: '', blockedFromClaimed: false, noneFromClaimed: false, reasonsTold: true, gone: false, inheritedNone: false, anyTool: true, serverOff: false, pluginOff: false, takenFromEarlier: false,
    ...overrides,
  };
}

/** The host's own categories, in the order the Go side lists them (`Definitions`). */
export const HOST_CATEGORIES: readonly HostCategory[] = [GENERAL, APPEARANCE, TERMINAL, EDITOR, DEVELOPER, TELEMETRY];

/** The same host, declaring the category `keymap` too: the real one does, and the Keyboard page is the page it makes. */
export function withKeymap(client: SettingsClient): SettingsClient {
  return {
    ...client,
    snapshot: async (scope) => {
      const answer = await client.snapshot(scope);
      return scope.kind === 'host' ? { ...answer, categories: { ...answer.categories, keymap: KEYMAP } } : answer;
    },
  };
}

/** The Agent access page as the Go side declares it (`internal/settings/agent_access.go`): a view of the host draws it, and it holds no setting. */
export const AGENT_ACCESS = category('agentAccess', 'Agent access', 'The agent server, and which connections agents may use.', 'LuShield', [], { order: 75, page: 'host:agent-access', pageOnly: true });

/** A host that declares the Agent access page. */
export function withAgentAccess(client: SettingsClient): SettingsClient {
  return {
    ...client,
    snapshot: async (scope) => {
      const answer = await client.snapshot(scope);
      return scope.kind === 'host' ? { ...answer, categories: { ...answer.categories, agentAccess: AGENT_ACCESS } } : answer;
    },
  };
}

/** The snapshot of a host with none of the settings changed and no secret stored. */
export function hostSnapshot(overrides: Readonly<Record<string, unknown>> = {}, stored: Readonly<Record<string, boolean>> = {}): HostSnapshot {
  const categories: Record<string, HostCategory> = {};
  const facts: Record<string, boolean> = {};
  for (const entry of HOST_CATEGORIES) {
    const settings: Record<string, HostSetting> = {};
    for (const [id, one] of Object.entries(entry.settings)) {
      if (one === undefined) {
        continue;
      }

      const key = `${entry.id}.${id}`;
      const sensitive = one.sensitive === true || one.type === 'password';
      settings[id] = sensitive || !Object.hasOwn(overrides, key) ? one : { ...one, value: overrides[key] };
      if (sensitive) {
        facts[key] = stored[key] ?? false;
      }
    }

    categories[entry.id] = { ...entry, settings };
  }

  return { categories, stored: facts };
}

export type FakeHost = {
  readonly client: SettingsClient;
  /** What the host holds now, by the id a commit takes (a secret's value is here and nowhere a snapshot reaches). */
  readonly values: Map<string, unknown>;
  readonly calls: { snapshot: number; readonly validate: Array<readonly [string, unknown]>; readonly commit: Array<Readonly<Record<string, unknown>>> };
  readonly pluginCalls: { inventory: number; readonly snapshot: string[]; readonly validate: Array<readonly [string, string, unknown]>; readonly commit: Array<readonly [string, Readonly<Record<string, unknown>>]> };
  readonly plugin: (plugin: SettingsPlugin, settings: readonly HostSetting[], pages?: readonly HostCategory[], root?: Pick<HostCategory, 'groups' | 'page' | 'pageOnly'>) => void;
  readonly removePlugin: (id: string) => void;
  /** The generation the host reports for an installed plugin now. */
  readonly inventoryGeneration: (id: string) => string | undefined;
  readonly inventoryListeners: () => number;
  /** Someone else changes a setting (another window, an agent): the host says so to every listener. */
  readonly change: (id: string, value: unknown) => void;
  /** The listeners that are registered now. */
  readonly listeners: () => number;
  /** The page's events connection came back: what was told while it was down is not replayed. */
  readonly reconnect: () => void;
  /** The listeners of the reconnect signal that are registered now. */
  readonly reconnectListeners: () => number;
  /** What the next validation or commit answers, once. */
  readonly next: { validate?: (id: string, value: unknown) => Promise<HostValidation> | HostValidation; commit?: (values: Readonly<Record<string, unknown>>) => Promise<HostCommit> | HostCommit; snapshot?: () => Promise<HostSnapshot> };
  readonly pendingRestart: Set<string>;
};

/** The categories of the ids a commit takes (`category.setting`), each once: what the host's `settings/changed` names. */
const categoriesOf = (ids: readonly string[]): string[] => [...new Set(ids.map((id) => id.split('.')[0] ?? ''))];

/** A host settings service in memory: the snapshot reflects every commit, a validation answers valid unless a test says otherwise, and `change` notifies as the real host's `settings/changed` does, with the categories of what was written. */
export function fakeHost(initial: Readonly<Record<string, unknown>> = {}, stored: Readonly<Record<string, boolean>> = {}): FakeHost {
  const values = new Map<string, unknown>(Object.entries(initial));
  const secrets = new Map<string, boolean>(Object.entries(stored));
  const listeners = new Set<(change: SettingsChange) => void>();
  const inventoryListeners = new Set<() => void>();
  const installed = new Map<string, { plugin: SettingsPlugin; schema: HostCategory; pages: readonly HostCategory[]; values: Map<string, unknown> }>();
  const pluginCalls: FakeHost['pluginCalls'] = { inventory: 0, snapshot: [], validate: [], commit: [] };
  const reconnects = new Set<() => void>();
  let loads = 0;
  const pendingRestart = new Set<string>();
  const calls: FakeHost['calls'] = { snapshot: 0, validate: [], commit: [] };
  const next: FakeHost['next'] = {};
  const snapshot = (): HostSnapshot => {
    const base = hostSnapshot(Object.fromEntries(values), Object.fromEntries(secrets));
    for (const [, one] of Object.entries(base.categories)) {
      for (const [id, entry] of Object.entries(one?.settings ?? {})) {
        if (one !== undefined && entry !== undefined && pendingRestart.has(`${one.id}.${id}`)) {
          (one.settings as Record<string, HostSetting>)[id] = { ...entry, pendingRestart: true };
        }
      }
    }

    return base;
  };

  const pluginSnapshot = (id: string): HostSnapshot => {
    const entry = installed.get(id);
    if (!entry) {
      throw new Error('Plugin unavailable.');
    }

    const settings = Object.fromEntries(Object.entries(entry.schema.settings).map(([key, one]) => {
      if (!one) {
        return [key, undefined];
      }

      const value = entry.values.has(key) ? entry.values.get(key) : one.value;
      const pendingRestart = one.pendingRestart === true || (one.requiresRestart === true && !Object.is(value, one.value));
      return [key, one.sensitive === true || one.type === 'password'
        ? { ...one, sensitive: true, value: '[REDACTED]', default: '[REDACTED]', options: [], fileSelection: null, pendingRestart }
        : { ...one, value, pendingRestart }];
    }));
    return { categories: { ...Object.fromEntries(entry.pages.map((page) => [page.id, page])), plugin: { ...entry.schema, settings } } };
  };

  const client: SettingsClient = {
    inventory: async () => {
      pluginCalls.inventory++;
      return [...installed.values()].map((entry) => entry.plugin);
    },
    onInventoryChanged: (listener) => {
      inventoryListeners.add(listener);
      return () => {
        inventoryListeners.delete(listener);
      };
    },
    snapshot: async (scope) => {
      if (scope.kind === 'plugin') {
        pluginCalls.snapshot.push(scope.pluginId);
        return pluginSnapshot(scope.pluginId);
      }

      calls.snapshot += 1;
      const answer = next.snapshot;
      next.snapshot = undefined;
      return answer === undefined ? snapshot() : answer();
    },
    validate: async (scope, id, value) => {
      if (scope.kind === 'plugin') {
        pluginCalls.validate.push([scope.pluginId, id, value]);
        return { valid: Object.hasOwn(installed.get(scope.pluginId)?.schema.settings ?? {}, id) };
      }

      calls.validate.push([id, value]);
      const answer = next.validate;
      next.validate = undefined;
      return answer === undefined ? { valid: true } : answer(id, value);
    },
    commit: async (scope, given) => {
      if (scope.kind === 'plugin') {
        pluginCalls.commit.push([scope.pluginId, { ...given }]);
        const entry = installed.get(scope.pluginId);
        if (!entry || Object.keys(given).some((key) => !Object.hasOwn(entry.schema.settings, key))) {
          throw new Error('Unknown plugin setting.');
        }

        for (const [key, value] of Object.entries(given)) {
          entry.values.set(key, value);
        }

        for (const listener of listeners) {
          listener({ kind: 'plugin', pluginId: scope.pluginId });
        }

        return { snapshot: pluginSnapshot(scope.pluginId), applied: true, uncertain: false, message: '' };
      }

      calls.commit.push({ ...given });
      const answer = next.commit;
      next.commit = undefined;
      if (answer !== undefined) {
        return answer(given);
      }

      for (const [id, value] of Object.entries(given)) {
        const one = hostSnapshot().categories[id.split('.')[0] ?? '']?.settings[id.split('.').slice(1).join('.')];
        if (one?.sensitive === true || one?.type === 'password') {
          secrets.set(id, value !== '' && value !== null);
        }

        values.set(id, value);
        if (one?.requiresRestart === true) {
          pendingRestart.add(id);
        }
      }

      for (const listener of [...listeners]) {
        listener({ kind: 'host', categories: categoriesOf(Object.keys(given)) });
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    onReconnect: (listener) => {
      reconnects.add(listener);
      return () => {
        reconnects.delete(listener);
      };
    },
  };

  return {
    client,
    values,
    calls,
    pluginCalls,
    plugin: (plugin, settings, pages = [], root = {}) => {
      loads += 1;
      // Each call is a new load of the plugin unless the test names the generation (a reload, an update).
      installed.set(plugin.id, { plugin: { generation: `g${String(loads)}`, ...plugin }, schema: category('plugin', 'Plugin', '', '', settings, root), pages, values: installed.get(plugin.id)?.values ?? new Map() });
      for (const listener of inventoryListeners) {
        listener();
      }
    },
    inventoryGeneration: (id) => installed.get(id)?.plugin.generation,
    removePlugin: (id) => {
      installed.delete(id);
      for (const listener of inventoryListeners) {
        listener();
      }
    },
    inventoryListeners: () => inventoryListeners.size,
    change: (id, value) => {
      values.set(id, value);
      for (const listener of [...listeners]) {
        listener({ kind: 'host', categories: categoriesOf([id]) });
      }
    },
    listeners: () => listeners.size,
    reconnect: () => {
      for (const listener of [...reconnects]) {
        listener();
      }
    },
    reconnectListeners: () => reconnects.size,
    next,
    pendingRestart,
  };
}

/** A session that does nothing and can be disposed: what a test of the control (which only makes and disposes one) holds. */
export function fakeSession(dispose: () => void = () => undefined): SettingsSession {
  const empty = { phase: 'ready' as const, entries: [] };
  return {
    getState: () => ({ phase: 'loading' }),
    subscribe: () => () => undefined,
    load: () => undefined,
    refresh: () => undefined,
    resetMaterial: async () => false,
    changedSinceOpen: () => [],
    revertToOpen: async () => false,
    validate: async () => ({ valid: true }),
    elsewhere: { getSnapshot: () => ({}), subscribe: () => () => undefined },
    announcements: { getSnapshot: () => ({ text: '', serial: 0 }), subscribe: () => () => undefined },
    plugins: { getSnapshot: () => empty, subscribe: () => () => undefined, refresh: () => undefined, onReloaded: () => () => undefined },
    dispose,
  };
}

export type FakeWindows = {
  readonly client: SettingsWindowClient;
  /** The host's event: a request to show Settings, or a show or a hide. */
  readonly emit: (request: SettingsRequest) => void;
  /** What the page asked of the host: the hides, the state reads, and the requests it said it had drawn, in order. */
  readonly calls: { hide: number; state: number; rendered: number[] };
  /** What `GetSettingsState` answers. */
  state: SettingsRequest;
  /** Settles `GetSettingsState` and `HideSettings` by failing, for a test. */
  failHide: boolean;
  /** Settles `SettingsRendered` by failing, for a test. */
  failRendered: boolean;
};

/** The host's window service as the Settings window reads it, answering from memory: the request it was last given, the event of each one, a count of the hides and the requests the page said it had drawn. */
export function fakeWindows(initial: SettingsRequest = { requestId: 1, target: '/settings?category=general', visible: true }): FakeWindows {
  const listeners = new Set<(request: SettingsRequest) => void>();
  const windows: FakeWindows = {
    calls: { hide: 0, state: 0, rendered: [] },
    state: initial,
    failHide: false,
    failRendered: false,
    emit: (request) => {
      windows.state = request;
      for (const listener of [...listeners]) {
        listener(request);
      }
    },
    client: {
      state: async () => {
        windows.calls.state += 1;
        return windows.state;
      },
      onState: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      hide: async () => {
        windows.calls.hide += 1;
        if (windows.failHide) {
          throw new Error('the host could not hide it');
        }
      },
      rendered: async (requestId) => {
        windows.calls.rendered.push(requestId);
        if (windows.failRendered) {
          throw new Error('the host could not take the answer');
        }
      },
    },
  };
  return windows;
}
