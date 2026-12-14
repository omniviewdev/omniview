/** The package, and what a host's entry does with it: the Markdown styling guide and the Overview page show the same, and the build typechecks the second. */
export const installCommand = 'pnpm add @omniviewdev/kit';

/** React and React DOM are peer dependencies of the package. */
export const peerNote = 'React and React DOM ^19.3.1 are peer dependencies.';

export const appExample = `import { MenuHost, Stack, Text, ThemeProvider } from '@omniviewdev/kit';
import '@omniviewdev/kit/styles.css';

export function App() {
  return (
    <ThemeProvider>
      <MenuHost>
        <Stack gap={8}>
          <Text>Preferences</Text>
        </Stack>
      </MenuHost>
    </ThemeProvider>
  );
}`;
