import { Button, GroupHeader, SettingsRow } from '@omniviewdev/kit';
import { useWorkspacePages } from '../workspacePages';

/** The way to the Resource Visuals page, where the rules are. */
export function ResourceVisualSettings({ level }: { readonly level: 'h3' | 'h4' }) {
  const openPage = useWorkspacePages();
  return openPage === undefined ? null : (
    <GroupHeader title="Rules" level={level === 'h3' ? 3 : 4}>
      <SettingsRow label="Rules and packs">
        <Button
          icon="paintbrush"
          onClick={() => {
            openPage('resource-visuals');
          }}
        >
          Open Resource Visuals
        </Button>
      </SettingsRow>
    </GroupHeader>
  );
}
