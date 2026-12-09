import { Guide, GuideHeading, GuideNote, GuideRow, Icon } from '@omniviewdev/kit';
import { GUIDE } from './historyWords';

// The one details popover of the Resource history page: the info mark at the start of its title. It holds the sentences the page does not carry, each beside the mark it explains: what recording is and how far a connection's access reaches,
// what each mark of the older details means, and what free disk space is. The marks are the same glyphs, for the same meanings, as the page and the Graph page draw.

export function GraphHistoryGuide() {
  return (
    <Guide label={GUIDE.label} align="start">
      <GuideHeading>{GUIDE.recording}</GuideHeading>
      <GuideRow mark={<Icon name="history" />}>{GUIDE.recordingRows.what}</GuideRow>
      <GuideRow mark={<Icon name="layers" />}>{GUIDE.recordingRows.all}</GuideRow>
      <GuideRow mark={<Icon name="circle-check" />}>{GUIDE.recordingRows.chosen}</GuideRow>
      <GuideRow mark={<Icon name="eye-off" />}>{GUIDE.recordingRows.access}</GuideRow>
      <GuideRow mark={<Icon name="circle-minus" />}>{GUIDE.recordingRows.noAccess}</GuideRow>
      <GuideRow mark={<Icon name="circle-minus" />}>{GUIDE.recordingRows.cannotRecord}</GuideRow>
      <GuideRow mark={<Icon name="circle-dashed" />}>{GUIDE.recordingRows.notListed}</GuideRow>
      <GuideRow mark={<Icon name="circle-dashed" />}>{GUIDE.recordingRows.removed}</GuideRow>
      <GuideNote>{GUIDE.recordingNotes.off}</GuideNote>
      <GuideNote>{GUIDE.recordingNotes.shown}</GuideNote>
      <GuideHeading>{GUIDE.usage}</GuideHeading>
      <GuideRow mark={<Icon name="gauge" />}>{GUIDE.usageRows.gauge}</GuideRow>
      <GuideRow mark={<Icon name="clock" />}>{GUIDE.usageRows.kept}</GuideRow>
      <GuideRow mark={<Icon name="status-warning" />}>{GUIDE.usageRows.near}</GuideRow>
      <GuideRow mark={<Icon name="triangle-alert" />}>{GUIDE.usageRows.at}</GuideRow>
      <GuideRow mark={<Icon name="status-warning" />}>{GUIDE.usageRows.large}</GuideRow>
      <GuideRow mark={<Icon name="database" />}>{GUIDE.usageRows.resources}</GuideRow>
      <GuideRow mark={<Icon name="history" />}>{GUIDE.usageRows.since}</GuideRow>
      <GuideNote>{GUIDE.usageRows.size}</GuideNote>
      <GuideHeading>{GUIDE.older}</GuideHeading>
      <GuideRow mark={<Icon name="shield" />}>{GUIDE.olderRows.sensitive}</GuideRow>
      <GuideRow mark={<Icon name="status-warning" />}>{GUIDE.olderRows.awaiting}</GuideRow>
      <GuideRow mark={<Icon name="loader-circle" />}>{GUIDE.olderRows.removing}</GuideRow>
      <GuideRow mark={<Icon name="clock" />}>{GUIDE.olderRows.waiting}</GuideRow>
      <GuideRow mark={<Icon name="pause" />}>{GUIDE.olderRows.paused}</GuideRow>
      <GuideRow mark={<Icon name="status-success" />}>{GUIDE.olderRows.removed}</GuideRow>
      <GuideRow mark={<Icon name="circle-half" />}>{GUIDE.olderRows.onDisk}</GuideRow>
      <GuideRow mark={<Icon name="archive" />}>{GUIDE.olderRows.kept}</GuideRow>
      <GuideRow mark={<Icon name="circle-dashed" />}>{GUIDE.olderRows.unknown}</GuideRow>
      <GuideRow mark={<Icon name="database" />}>{GUIDE.olderRows.shared}</GuideRow>
      <GuideHeading>{GUIDE.clear}</GuideHeading>
      <GuideRow mark={<Icon name="loader-circle" />}>{GUIDE.clearRows.clearing}</GuideRow>
      <GuideRow mark={<Icon name="pause" />}>{GUIDE.clearRows.paused}</GuideRow>
      <GuideRow mark={<Icon name="circle-half" />}>{GUIDE.clearRows.stopped}</GuideRow>
      <GuideRow mark={<Icon name="status-success" />}>{GUIDE.clearRows.cleared}</GuideRow>
      <GuideRow mark={<Icon name="circle-half" />}>{GUIDE.clearRows.onDisk}</GuideRow>
      <GuideRow mark={<Icon name="database" />}>{GUIDE.clearRows.shared}</GuideRow>
      <GuideRow mark={<Icon name="ellipsis" />}>{GUIDE.clearRows.more}</GuideRow>
      <GuideRow mark={<Icon name="status-warning" />}>{GUIDE.clearRows.lost}</GuideRow>
      <GuideHeading>{GUIDE.disk}</GuideHeading>
      <GuideRow mark={<Icon name="hard-drive" />}>{GUIDE.diskRows.deletes}</GuideRow>
      <GuideNote>{GUIDE.diskNotes.compact}</GuideNote>
    </Guide>
  );
}
