import type { FC } from 'react';
import { Menu } from '@omniviewdev/base-ui';
import { LuTrash } from 'react-icons/lu';
import { useResourceMutations, type AccessRoute, type ResourceReference } from '@omniviewdev/runtime';

type Props = {
  plugin: string;
  route: AccessRoute;
  reference: ResourceReference;
  onHover: () => void;
};

/** Native admission owns the approval for this exact target. */
export const DeleteAction: FC<Props> = ({ reference, plugin, route, onHover }) => {
  const { mutation } = useResourceMutations({ pluginID: plugin });

  return (
    <Menu.Item
      startDecorator={<LuTrash />}
      onMouseEnter={onHover}
      onClick={() => {
        mutation.mutate({ route, reference, operation: 'delete', input: { kind: 'null' } });
      }}
    >
      Delete
    </Menu.Item>
  );
};

export default DeleteAction;
