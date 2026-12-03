// Drive the actual filter controls. The count is the rendered label, not a number reconstructed from the table.
export const stateTrigger = (page) => page.locator('button[data-ov-filter-field="state"]');
export const stateList = (page) => page.getByRole('group', { name: 'State values', exact: true });
export const clearFilters = (page) => page.getByRole('button', { name: 'Clear search and filters', exact: true });

export async function openState(page) {
  const list = stateList(page);
  if (!(await list.isVisible())) await stateTrigger(page).click();
  await list.getByRole('checkbox', { name: 'Running', exact: true }).waitFor();
  return list;
}

export async function stateCounts(page) {
  const list = await openState(page);
  await list.locator('[data-ov-part="option-count"]').first().waitFor();
  return list.locator('[data-ov-part="filter-option"]').evaluateAll((rows) => rows.map((row) => ({
    label: row.querySelector('[data-ov-part="option-label"]')?.textContent?.trim() ?? '',
    count: row.querySelector('[data-ov-part="option-count"]')?.textContent?.trim() ?? '',
    selected: row.querySelector('input[type=checkbox]')?.checked ?? row.getAttribute('aria-pressed') === 'true',
  })));
}

export async function toggleState(page, label) {
  const list = await openState(page);
  await list.getByRole('checkbox', { name: label, exact: true }).click();
  await page.keyboard.press('Escape');
  await list.waitFor({ state: 'hidden' });
}
