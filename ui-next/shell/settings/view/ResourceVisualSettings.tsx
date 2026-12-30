import { Button, SettingsRow } from '@omniviewdev/kit';
import { useWorkspacePages } from '../workspacePages';

/** The way to the Resource Visuals page, where the rules are. */
export function ResourceVisualSettings() {
  const openPage = useWorkspacePages();
  return openPage === undefined ? null : (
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
  );
}
