import { addressKey } from '@omniviewdev/runtime/ui/v2';
import { lazy } from 'react';
import type { OpenSubject } from '../../../shell/panel/subject';
import { HostSection } from '../detail/HostSection';
import type { HostProblems } from '../../../shell/panel/problems/hostProblems';
import { SECTION_ID, TITLE } from './section';
import type { FindingsSubject } from './subject';

// What a detail page is given to draw its Findings section with. The section is for one object: another object is another section.

const FindingsSection = lazy(async () => import('./FindingsSection'));

export type { FindingsSubject };

export type FindingsSlotProps = {
  readonly host: HostProblems;
  readonly subject: FindingsSubject;
  readonly open: OpenSubject;
  /** Brings the Problems tool on screen. */
  readonly showProblems: () => void;
};

export function FindingsSlot(props: FindingsSlotProps) {
  'use no memo';

  const { plugin, connection, address } = props.subject;
  return (
    <HostSection
      id={SECTION_ID}
      title={TITLE}
      identity={JSON.stringify([plugin, connection, addressKey(address)])}
      awaited
    >
      <FindingsSection {...props} />
    </HostSection>
  );
}
