// A sidebar with more than one tree in a real engine, on the fixture's `?case=panes` (fixture.tsx: the real `Shell` over the real layout model): what jsdom cannot read, with a real pointer and real keys. shell-probe.mjs runs it
// (section `panes`) in WebKit and Chromium at 1440 x 900 and 1280 x 800. The name starts each line of a failure:
//
//   panes.fills     the panes fill the sidebar; the first header is 41 px and the others 32, the bodies share the rest by weight, and nothing sticks out sideways
//   panes.drag      the edge follows the pointer, and only the tracks change while it does; Escape puts it back; a press without a move changes nothing; a double click goes back to the default
//   panes.keys      the arrows (16, 64 with Shift), Home, Enter
//   panes.close     a drag far under the minimum closes the pane, whose header stands at the bottom and says its status; the title opens it at the size it had
//   panes.f6        F6 and Shift+F6 go through every pane, to its tree or, closed, to its title
//   panes.current   one entry is selected in all the trees, and it is in sight
//   panes.column    Mod+B: one item for each pane, whose flyout has its tree, and back at the sizes there were
//   panes.natural   a pane that nobody sized is as high as its tree, and follows it when a group closes and opens
//   panes.scroll    in a window too low for every least height each open body has 88 px, the stack scrolls with the header of the pane in view at its top, F6 brings a pane into view, there are no edges, and nothing of it is saved
//   panes.order     a header that is dragged and dropped moves its pane, and so does Alt with Up on a title, which keeps the focus; the list of views hides one
//   panes.actions   a header's commands are seen with the pointer or the focus on its pane
//   panes.axe       axe-core: nothing serious or critical
//   panes.errors    the page raised no error and no request failed
import path from 'node:path';
import { NATIVE_VIEWPORTS, open } from './harness.mjs';

const MIN = 88;

const read = (page) =>
  page.evaluate(() => {
    const box = (el) => {
      const { x, y, width, height } = el.getBoundingClientRect();
      return { x, y, width, height, bottom: y + height };
    };
    const nav = document.querySelector('[data-shell-part="sidebarHandle"]').previousElementSibling;
    return {
      nav: box(nav),
      sideways: nav.scrollWidth > nav.clientWidth,
      panes: [...nav.querySelectorAll('[data-ov-part="pane"]')].map((pane) => ({
        region: pane.dataset.shellRegion,
        open: pane.dataset.ovOpen === 'true',
        head: box(pane.querySelector('[data-ov-part="pane-header"]')),
        body: pane.querySelector('[data-ov-part="pane-body"]')?.getBoundingClientRect().height ?? 0,
        text: pane.querySelector('[data-ov-part="pane-header"]').innerText,
      })),
      selected: [...document.querySelectorAll('[role="treeitem"][aria-selected="true"]')].map(
        (row) => {
          const tree = row.closest('[role="tree"]').getBoundingClientRect();
          const { top, bottom } = row.getBoundingClientRect();
          return {
            id: row.dataset.ovId,
            inSight: top >= tree.top - 1 && bottom <= tree.bottom + 1,
          };
        },
      ),
      region: document.activeElement?.closest('[data-shell-region]')?.dataset.shellRegion,
      role:
        document.activeElement?.getAttribute('role') ??
        document.activeElement?.tagName.toLowerCase(),
      layout: window.__panel.getSnapshot().sidebar,
    };
  });

export async function panesSection({ browser, engine, origin, axe, shots, fail, record }) {
  for (const [name, viewport] of Object.entries(NATIVE_VIEWPORTS)) {
    const where = `${engine} ${name}`;
    const { page, context, errors } = await open(
      browser,
      `${origin}/shell/probes/fixture.html?case=panes`,
      viewport,
    );
    const expect = (what, ok, said) => {
      if (!ok)
        fail(
          `panes ${where}`,
          `panes.${what}: ${typeof said === 'string' ? said : JSON.stringify(said)}`,
        );
    };
    const edge = page.getByRole('separator', { name: 'Resize Items and Orders' });
    const now = async () => Number(await edge.getAttribute('aria-valuenow'));
    const title = (text) => page.getByRole('region', { name: text }).locator('h2 button');
    /** Presses on the edge and moves by `by` px. The caller lets go. */
    const drag = async (by) => {
      const box = await edge.boundingBox();
      await page.mouse.move(box.x + 60, box.y + box.height / 2);
      await page.mouse.down();
      if (by !== 0) await page.mouse.move(box.x + 60, box.y + box.height / 2 + by, { steps: 6 });
      await page.evaluate(
        () =>
          new Promise((done) => {
            requestAnimationFrame(() => requestAnimationFrame(done));
          }),
      );
    };
    try {
      await edge.waitFor();
      const first = await read(page);
      const start = await now();
      const room = first.nav.height - 41 - 32 - 32;
      expect(
        'fills',
        first.panes.map(({ head }) => head.height).join() === '41,32,32' &&
          Math.abs(
            first.panes.reduce((sum, pane) => sum + pane.head.height + pane.body, 0) -
              first.nav.height,
          ) <= 1,
        first,
      );
      expect('fills', Math.abs(start - (room * 100) / 180) <= 1 && !first.sideways, {
        start,
        room,
      });
      expect(
        'fills',
        first.panes.map(({ open: is }) => is).join() === 'true,true,false' &&
          first.panes.map(({ region }) => region).join() === 'sidebar,sidebar:orders,sidebar:notes',
        first.panes,
      );
      expect(
        'current',
        first.selected.length === 1 &&
          first.selected[0].id === 'late-9' &&
          first.selected[0].inSight,
        first.selected,
      );
      if (shots) await page.screenshot({ path: path.join(shots, `panes-${engine}-${name}.png`) });

      await drag(0);
      await page.evaluate(() => {
        window.__changed = [];
        const nav = document.querySelector('[data-ov-part="pane-stack"]').parentElement;
        new MutationObserver((records) => {
          for (const { target, attributeName } of records)
            window.__changed.push(`${target.dataset?.ovPart} ${attributeName}`);
        }).observe(nav, { subtree: true, childList: true, characterData: true, attributes: true });
      });
      await page.mouse.move((await edge.boundingBox()).x + 60, first.panes[1].head.y - 100, {
        steps: 8,
      });
      await page.evaluate(
        () =>
          new Promise((done) => {
            requestAnimationFrame(() => requestAnimationFrame(done));
          }),
      );
      const changed = await page.evaluate(() => [...new Set(window.__changed)]);
      expect('drag', changed.join() === 'pane-stack style', changed);
      expect(
        'drag',
        Math.abs((await read(page)).panes[1].head.y - (first.panes[1].head.y - 100)) <= 2,
        'the edge did not follow the pointer',
      );
      await page.keyboard.press('Escape');
      await page.mouse.up();
      expect(
        'drag',
        (await now()) === start && (await read(page)).panes[1].head.y === first.panes[1].head.y,
        'Escape did not put the edge back',
      );
      await drag(-100);
      await page.mouse.up();
      expect(
        'drag',
        (await now()) === start - 100,
        `released at ${await now()}, expected ${start - 100}`,
      );
      await drag(0);
      await page.mouse.up();
      expect('drag', (await now()) === start - 100, 'a press without a move changed the sizes');
      await edge.dblclick();
      expect('drag', (await now()) === start, 'a double click did not reset the sizes');

      await edge.focus();
      const pressed = [];
      for (const key of ['ArrowDown', 'Shift+ArrowUp', 'Home', 'Enter']) {
        await page.keyboard.press(key);
        pressed.push(await now());
      }
      expect('keys', pressed.join() === [start + 16, start - 48, MIN, start].join(), pressed);

      await page.keyboard.press('Shift+ArrowUp');
      await drag(viewport.height);
      await page.mouse.up();
      const closed = await read(page);
      expect(
        'close',
        !closed.panes[1].open &&
          closed.panes[1].text.includes('2 late') &&
          Math.abs(closed.panes[2].head.bottom - closed.nav.bottom) <= 1,
        closed.panes,
      );
      expect('close', closed.region === 'sidebar:orders' && closed.role === 'button', {
        region: closed.region,
        role: closed.role,
      });
      if (shots)
        await page.screenshot({ path: path.join(shots, `panes-closed-${engine}-${name}.png`) });

      const visit = async (key) => {
        await page.keyboard.press(key);
        const { region, role } = await read(page);
        return `${region} ${role}`;
      };
      const walk = [
        await visit('F6'),
        await visit('F6'),
        await visit('Shift+F6'),
        await visit('Shift+F6'),
        await visit('Shift+F6'),
      ];
      expect(
        'f6',
        walk[0] === 'sidebar:notes button' &&
          walk[1].startsWith('island') &&
          walk.slice(2).join() === 'sidebar:notes button,sidebar:orders button,sidebar treeitem',
        walk,
      );
      await title('Orders').press('ArrowRight');
      expect(
        'close',
        (await now()) === start - 64,
        `opened again at ${await now()}, it was ${start - 64}`,
      );

      const seen = () =>
        page
          .getByRole('region', { name: 'Items' })
          .locator('[data-ov-part="pane-actions"]')
          .evaluate((el) => getComputedStyle(el).opacity);
      await page.mouse.move(viewport.width / 2, viewport.height / 2);
      await title('Orders').focus();
      expect(
        'actions',
        (await seen()) === '0',
        'the commands of a pane without the pointer or the focus are seen',
      );
      await title('Items').hover();
      expect(
        'actions',
        (await seen()) === '1',
        'the commands of the pane under the pointer are not seen',
      );

      const mod = await page.evaluate(() => (/Mac/.test(navigator.platform) ? 'Meta' : 'Control'));
      await page.keyboard.press(`${mod}+b`);
      const item = page.getByRole('button', { name: 'Orders', exact: true });
      await item.focus();
      await page.keyboard.press('ArrowRight');
      expect(
        'column',
        (await page
          .getByRole('menu', { name: 'Orders' })
          .getByRole('menuitem', { name: /Late/ })
          .count()) === 1,
        'the flyout of Orders has not its group',
      );
      expect(
        'column',
        (await item.getAttribute('aria-current')) === 'true',
        'the item of the pane that holds the page is not marked',
      );
      if (shots)
        await page.screenshot({ path: path.join(shots, `panes-column-${engine}-${name}.png`) });
      await page.keyboard.press('Escape');
      await page.keyboard.press(`${mod}+b`);
      expect('column', (await now()) === start - 64, 'the sizes changed with the sidebar');

      const bodies = async () => (await read(page)).panes.map(({ body }) => body);
      await edge.dblclick();
      const late = page
        .getByRole('region', { name: 'Orders' })
        .getByRole('treeitem', { name: /^Late/ });
      await late.click();
      // Two rows are less than the least height of a body.
      await page
        .waitForFunction(
          (least) =>
            document.querySelectorAll('[data-ov-part="pane-body"]')[1]?.getBoundingClientRect()
              .height === least,
          MIN,
        )
        .catch(() => undefined);
      expect('natural', (await bodies())[1] === MIN, await bodies());
      await late.click();
      await page
        .waitForFunction(
          (least) =>
            document.querySelectorAll('[data-ov-part="pane-body"]')[1]?.getBoundingClientRect()
              .height > least,
          MIN,
        )
        .catch(() => undefined);
      expect(
        'natural',
        (await now()) === start,
        `the panes did not go back to ${start} when the group opened: ${await now()}`,
      );

      const before = (await read(page)).layout;
      await page.setViewportSize({ width: viewport.width, height: 340 });
      await page
        .waitForFunction(() =>
          document.querySelector('[data-ov-part="pane-stack"]').hasAttribute('data-ov-scrolls'),
        )
        .catch(() => undefined);
      expect(
        'scroll',
        (await bodies()).join() === `${MIN},${MIN},0` &&
          (await page.getByRole('separator', { name: /^Resize .* and / }).count()) === 0,
        await bodies(),
      );
      await page.getByRole('region', { name: 'Items' }).getByRole('treeitem').first().focus();
      await page.keyboard.press('F6');
      await page.waitForTimeout(100);
      const low = await read(page);
      expect(
        'scroll',
        low.region === 'sidebar:orders' &&
          low.panes[1].head.y >= low.nav.y - 1 &&
          low.panes[1].head.bottom + MIN <= low.nav.bottom + 1,
        low.panes[1],
      );
      await page.locator('[data-ov-part="pane-stack"]').evaluate((stack) => {
        stack.scrollTop = 20;
      });
      expect(
        'scroll',
        Math.abs((await read(page)).panes[0].head.y - low.nav.y) <= 1,
        'the header of the first pane did not stay at the top',
      );
      if (shots)
        await page.screenshot({ path: path.join(shots, `panes-low-${engine}-${name}.png`) });
      await page.setViewportSize(viewport);
      await page
        .waitForFunction(
          () =>
            !document.querySelector('[data-ov-part="pane-stack"]').hasAttribute('data-ov-scrolls'),
        )
        .catch(() => undefined);
      expect(
        'scroll',
        JSON.stringify((await read(page)).layout) === JSON.stringify(before),
        'a low window was saved',
      );

      const order = async () => (await read(page)).panes.map(({ region }) => region).join();
      const from = await title('Notes').boundingBox(),
        to = await title('Orders').boundingBox();
      await page.mouse.move(from.x + 30, from.y + 8);
      await page.mouse.down();
      await page.mouse.move(to.x + 30, to.y - 20, { steps: 8 });
      await page.mouse.up();
      expect(
        'order',
        (await order()) === 'sidebar,sidebar:notes,sidebar:orders',
        `after a drag: ${await order()}`,
      );
      expect('order', !(await read(page)).panes[1].open, 'the drop of a header opened its pane');
      await title('Orders').focus();
      await page.keyboard.press('Alt+ArrowUp');
      expect(
        'order',
        (await order()) === 'sidebar,sidebar:orders,sidebar:notes' &&
          (await read(page)).region === 'sidebar:orders',
        `after Alt and Up: ${await order()}, focus in ${(await read(page)).region}`,
      );
      await title('Orders').hover();
      await page.getByRole('button', { name: 'More actions for Orders' }).click();
      await page.getByRole('menuitem', { name: 'Choose views…' }).click();
      const list = page.getByRole('dialog', { name: 'Sidebar views' });
      await list.waitFor();
      if (shots)
        await page.screenshot({ path: path.join(shots, `panes-views-${engine}-${name}.png`) });
      await list.getByRole('checkbox', { name: /Notes/ }).click();
      expect(
        'order',
        (await order()) === 'sidebar,sidebar:orders',
        `after Notes was hidden: ${await order()}`,
      );
      await list.getByRole('checkbox', { name: /Notes/ }).click();
      await page.keyboard.press('Escape');
      expect(
        'order',
        (await list.count()) === 0 && (await order()) === 'sidebar,sidebar:orders,sidebar:notes',
        await order(),
      );

      if (axe !== undefined) {
        await page.addScriptTag({ content: axe });
        const found = await page.evaluate(async () =>
          (await window.axe.run(document)).violations
            .filter(({ impact }) => impact === 'serious' || impact === 'critical')
            .map(({ id, nodes }) => `${id}: ${nodes[0].html}`),
        );
        expect('axe', found.length === 0, found);
      }
    } catch (error) {
      expect('errors', false, String(error));
    }
    expect('errors', errors.length === 0, errors);
    record(where, 'done');
    await context.close();
  }
}
