// A sidebar with more than one tree in a real engine, on the fixture's `?case=panes` (fixture.tsx: the real `Shell` over the real layout model): what jsdom cannot read, with a real pointer and real keys. shell-probe.mjs runs it
// (section `panes`) in WebKit and Chromium at 1440 x 900 and 1280 x 800. The name starts each line of a failure:
//
//   panes.list      the panes are one list: the first header is 40 px and the others 32, each body is as high as its tree, nothing sticks out sideways, and the stack is the one thing that scrolls
//   panes.toggle    the sidebar's toggle keeps its place while the list scrolls, and no row is drawn under it
//   panes.close     a closed pane is its header, at its place, and says its status; the title opens it
//   panes.f6        F6 and Shift+F6 go through every pane, to its tree or, closed, to its title
//   panes.current   one entry is selected in all the trees, and it is in sight
//   panes.column    Mod+B: one item for each pane, whose flyout has its tree, and back as it was
//   panes.order     a header that is dragged and dropped moves its pane, and so does Alt with Up on a title, which keeps the focus; the list of views hides one
//   panes.actions   a header's commands are seen with the pointer or the focus on its pane, and a press on one reaches it: nothing lies over it
//   panes.axe       axe-core: nothing serious or critical
//   panes.errors    the page raised no error and no request failed
import path from 'node:path';
import { NATIVE_VIEWPORTS, open } from './harness.mjs';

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
      scrollers: [...nav.querySelectorAll('*')]
        .filter((el) => /auto|scroll/.test(getComputedStyle(el).overflowY))
        .map((el) => el.dataset.ovPart),
      toggle: box(nav.querySelector('[aria-label="Collapse sidebar"]')),
      height: nav.querySelector('[data-ov-part="pane-stack"]').scrollHeight,
      panes: [...nav.querySelectorAll('[data-ov-part="pane"]')].map((pane) => ({
        region: pane.dataset.shellRegion,
        open: pane.dataset.ovOpen === 'true',
        head: box(pane.querySelector('[data-ov-part="pane-header"]')),
        body: pane.querySelector('[data-ov-part="pane-body"]')?.getBoundingClientRect().height ?? 0,
        tree: pane.querySelector('[role="tree"]')?.getBoundingClientRect().height ?? 0,
        text: pane.querySelector('[data-ov-part="pane-header"]').innerText,
      })),
      selected: [...document.querySelectorAll('[role="treeitem"][aria-selected="true"]')].map(
        (row) => {
          const tree = row.closest('[data-ov-part="pane-stack"]').getBoundingClientRect();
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
    const title = (text) => page.getByRole('region', { name: text }).locator('h2 button');
    const stack = page.locator('[data-ov-part="pane-stack"]');
    try {
      await title('Orders').waitFor();
      const first = await read(page);
      expect(
        'list',
        first.panes.map(({ head }) => head.height).join() === '40,32,32' &&
          first.panes.every(({ body, tree }) => body === tree) &&
          first.scrollers.join() === 'pane-stack' &&
          Math.abs(
            first.panes.reduce((sum, pane) => sum + pane.head.height + pane.body, 0) - first.height,
          ) <= 1 &&
          !first.sideways,
        first,
      );
      expect(
        'list',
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

      const scrolled = async (top) => {
        await stack.evaluate((el, to) => {
          el.scrollTop = to;
        }, top);
        return read(page);
      };
      const low = await scrolled(60);
      expect(
        'toggle',
        low.toggle.y === first.toggle.y &&
          low.panes[0].head.y < low.nav.y &&
          (await page.evaluate(({ x, y, width, height }) => {
            const hit = document.elementFromPoint(x + width / 2, y + height / 2);
            return hit?.closest('[aria-label="Collapse sidebar"]') !== null;
          }, low.toggle)),
        low.toggle,
      );

      await title('Orders').click();
      const closed = await read(page);
      expect(
        'close',
        !closed.panes[1].open &&
          closed.panes[1].text.includes('2 late') &&
          Math.abs(closed.panes[2].head.y - closed.panes[1].head.bottom) <= 1,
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
      expect('close', (await read(page)).panes[1].open, 'the title did not open its pane');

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
      // Of the first header, whose corner has the sidebar's toggle; the others may be scrolled out of sight.
      const under = await page.evaluate(() =>
        [
          ...document.querySelectorAll(
            '[data-ov-part="pane"]:first-child [data-ov-part="pane-actions"] button, [aria-label="Collapse sidebar"]',
          ),
        ].flatMap((button) => {
          const { x, y, width, height } = button.getBoundingClientRect();
          const hit = document.elementFromPoint(x + width / 2, y + height / 2)?.closest('button');
          return hit === button
            ? []
            : [`${button.ariaLabel} lies under ${hit?.ariaLabel ?? 'something that is no button'}`];
        }),
      );
      expect('actions', under.length === 0, under.join(', '));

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
      expect(
        'column',
        (await read(page)).panes.map(({ open: is }) => is).join() === 'true,true,false',
        'the panes changed with the sidebar',
      );

      // A group that closes leaves the list shorter, and what is under it in it.
      const late = page
        .getByRole('region', { name: 'Orders' })
        .getByRole('treeitem', { name: /^Late/ });
      const long = (await read(page)).panes[1].body;
      await late.click();
      await page.waitForTimeout(100);
      const short = (await read(page)).panes[1];
      expect('list', short.body < long && short.body === short.tree, { long, short });
      await title('Notes').scrollIntoViewIfNeeded();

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
