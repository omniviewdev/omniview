import type { ContextV1, DetailPageV1, DetailView } from '@omniviewdev/runtime/ui/pages/v1';
import { useFindings, type ResourceReference } from '@omniviewdev/runtime/ui/v2';
import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Row } from '../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/problems/desktop/models';
import { installDialog } from '../../shell/palette/testing';
import { acme } from '../testing';
import { fakeFindingService } from './checks/testing';
import { PluginHost, type PluginHostProps } from './PluginHost';
import type { PluginEntry } from '../loader/pluginStore';
import { fakeProblemsService } from './problems/testing';

// The findings of an object on its detail page, through the host, against an invented plugin (Acme) whose page reports the reference of the object it shows: the host draws them after the page's own sections, for the plugin,
// the connection the page is read in and the object.

const REFERENCE: ResourceReference = {
  address: {
    provider: 'acme',
    authority: 'a-1',
    type: 'sprockets',
    scope: [{ dimension: 'bay', value: 'east' }],
    id: 'alpha',
  },
};

const view: DetailView = {
  state: { role: 'running', label: 'Running' },
  facts: [{ text: 'Sprocket' }],
  tabs: {
    overview: {
      kind: 'overview',
      sections: [
        {
          id: 'details',
          kind: 'kv',
          title: 'Details',
          rows: [{ label: 'Bay', cell: { kind: 'text', text: 'east' } }],
        },
      ],
    },
  },
};

const page: DetailPageV1 = {
  kind: 'detail',
  resourceType: 'type:acme/sprockets',
  definition: {
    kind: 'Sprocket',
    tile: { icon: 'box' },
    identity: { name: 'name', facets: ['bay'] },
    tabs: [{ id: 'overview', label: 'Overview' }],
  },
  usePage: (context: ContextV1) => ({
    scope: [{ label: 'Connection', icon: 'server', text: context.route.connection ?? 'none' }],
    source: { state: { kind: 'ready' }, view, refreshing: false, refresh: async () => undefined },
    resourceReference: REFERENCE,
  }),
};

/** What the page itself reads of the findings of the object it shows. */
function Reads({ context }: { readonly context: ContextV1 }) {
  const answer = useFindings(context.findings, {
    pluginID: context.plugin,
    route: { connection: context.route.connection ?? '' },
    reference: REFERENCE,
  });
  return (
    <p>
      own:{' '}
      {answer.state === 'ready'
        ? answer.findings.map((finding) => finding.sentence).join() || 'none'
        : answer.state}
    </p>
  );
}

const reading: DetailPageV1 = {
  ...page,
  usePage: (context: ContextV1) => ({
    ...page.usePage(context),
    source: {
      state: { kind: 'ready' },
      view: {
        ...view,
        tabs: { overview: { kind: 'custom', content: <Reads context={context} /> } },
      },
      refreshing: false,
      refresh: async () => undefined,
    },
  }),
};

const noShells = Object.freeze([]);

const row: Row = {
  id: 'r-1',
  source: 'checks',
  key: 'f:f-1',
  severity: 'error',
  label: 'Sprocket without teeth',
  title: 'sprocket alpha has no tooth.',
  sourceName: 'acme',
  targetName: 'alpha',
  subject: { kind: 'resource', plugin: 'acme', connection: 'north', reference: REFERENCE },
  firstSeen: '',
  lastSeen: '',
  count: 1,
  state: 'open',
};

beforeEach(() => {
  installDialog();
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.location.hash = '';
});

function mount(findings: ReturnType<typeof fakeFindingService>, sprocket: DetailPageV1 = page) {
  const entries: readonly PluginEntry[] = [
    {
      id: 'acme',
      name: 'Acme plugin',
      phase: 'ready',
      contribution: acme({ pages: { ...acme().pages, sprocket } }),
    },
  ];
  const plugins = { getSnapshot: () => entries, subscribe: () => () => undefined };
  const props: PluginHostProps = {
    plugins,
    inventory: 'ready',
    link: {
      plugin: 'acme',
      page: 'sprocket',
      connection: 'north',
      params: { name: 'alpha', bay: 'east' },
    },
    onRetry: vi.fn(),
    onRetryInventory: vi.fn(),
    terminals: { shells: { getSnapshot: () => noShells, subscribe: () => () => undefined } },
    problemsService: fakeProblemsService(findings).api,
  };
  render(<PluginHost {...props} />);
}

describe('the Findings section of a detail page', () => {
  it("is drawn in the Overview after the page's own sections, for the object the page shows", async () => {
    const findings = fakeFindingService();
    findings.ofResources([row]);
    mount(findings);

    // The page, its lazily read section and the reads behind it each take turns, and a first render of the host is slow on a busy machine: what is waited for is an event, with room.
    const section = await waitFor(
      () => {
        const found = document.querySelector<HTMLElement>('[data-detail-section="host/findings"]');
        expect(found).not.toBeNull();
        return found!;
      },
      { timeout: 8000 },
    );
    expect(section.textContent).toContain('Sprocket without teeth');
    expect(
      document.querySelector('[data-detail-section="details"]')?.compareDocumentPosition(section),
    ).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
  });

  it('gives the page the findings of its own checks to read', async () => {
    const findings = fakeFindingService();
    findings.runsChecks([{ id: 'fixture/a', type: 'sprockets' }]);
    findings.ofResources([{ ...row, labels: { check: 'fixture/a' } }]);
    mount(findings, reading);

    expect(
      await screen.findByText('own: sprocket alpha has no tooth.', undefined, { timeout: 8000 }),
    ).toBeInTheDocument();
  });

  it('opens the Problems tool from the line that says a check could not judge', async () => {
    const findings = fakeFindingService();
    findings.covers({
      rows: [
        {
          type: 'sprockets',
          check: 'fixture/a',
          cleared: 0,
          unknown: { missing: 1 },
          skipped: 0,
          evidenceErrors: 0,
          quarantined: false,
          refused: [],
        },
      ],
    });
    const user = userEvent.setup();
    mount(findings);

    await user.click(
      await screen.findByRole('button', { name: 'Open Problems' }, { timeout: 8000 }),
    );

    expect(
      await screen.findByRole('searchbox', { name: 'Search problems' }, { timeout: 8000 }),
    ).toBeInTheDocument();
  });
});
