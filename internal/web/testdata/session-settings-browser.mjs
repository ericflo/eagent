// Exercises live session settings (#/s/<id>/settings), the toolbar Reload
// button, and #/config's running-sessions reload dialog in real Chromium.
// node session-settings-browser.mjs <base> <id>
import assert from 'node:assert/strict';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [base, id] = process.argv.slice(2);
const moduleName = process.env.EAGENT_PLAYWRIGHT_MODULE;
const { chromium } = await import(path.isAbsolute(moduleName) ? pathToFileURL(moduleName).href : moduleName);

const browser = await chromium.launch({ headless: true });
try {
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));

  // 1. Open the live session and click the model badge to enter Settings tab.
  await page.goto(`${base}/#/s/${id}/chat`);
  const tools = page.locator('.tabs .tools');
  await tools.locator('#session-reload').waitFor();
  await tools.locator('a.badge.model').waitFor();
  await tools.locator('a.badge.model').click();

  // 2. Live settings tab loads with glm active and Reload session enabled.
  await page.locator('#ss-reload-btn').waitFor();
  assert.equal(await page.locator('#ss-reload-btn').isDisabled(), false);
  const tickInput = page.getByLabel('Seconds between progress looks');
  await tickInput.waitFor();
  assert.equal(await tickInput.inputValue(), '30');

  // 3. Switch live preset to openai-high and adjust tick_seconds, then Apply live.
  await page.locator('.quick .chip-btn').filter({ hasText: /^openai-high$/ }).click();
  await tickInput.fill('45');
  await tickInput.press('Tab');
  await page.locator('#ss-savebar.dirty').waitFor();
  await page.getByRole('button', { name: 'Apply live', exact: true }).click();
  await page.locator('#toasts .toast').filter({ hasText: /Applied/i }).first().waitFor({ timeout: 5000 });
  await tools.locator('.badge.model').getByText('gpt-6-astra', { exact: true }).waitFor({ timeout: 5000 });
  assert.equal(await tickInput.inputValue(), '45');

  // 3b. Pick a specific model via the searchable picker and save session as a reusable preset.
  await page.locator('.route.model button.pick').click();
  await page.locator('.picker input.search').fill('GLM-5.3');
  await page.locator('.picker .prow').filter({ hasText: 'Together AI' }).first().click();
  await page.locator('.route.model .seg button').filter({ hasText: /^medium$/ }).click();
  await page.getByRole('button', { name: 'Apply live', exact: true }).click();
  await tools.locator('.badge.model').getByText('GLM-5.3', { exact: true }).waitFor({ timeout: 5000 });
  await page.locator('.route.model .seg button.on .e').getByText('medium', { exact: true }).waitFor({ timeout: 5000 });

  await page.locator('#ss-savebar').getByRole('button', { name: 'Save as preset…', exact: true }).click();
  await page.locator('#modal input').fill('my-live-snap');
  await page.locator('#modal').getByRole('button', { name: 'Save preset', exact: true }).click();
  await page.locator('#toasts .toast').filter({ hasText: /my-live-snap/ }).first().waitFor({ timeout: 5000 });
  await page.locator('.quick .chip-btn.on').getByText('my-live-snap', { exact: true }).waitFor({ timeout: 5000 });

  // 3c. Verify no unintended horizontal overflow on desktop and mobile widths.
  const desktopOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  assert.equal(desktopOverflow, false, 'desktop settings page overflows horizontally');
  await page.setViewportSize({ width: 390, height: 844 });
  const mobileOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  assert.equal(mobileOverflow, false, 'mobile settings page overflows horizontally');
  await page.setViewportSize({ width: 1280, height: 900 });

  // 4. Open #/config, change project config to openai-low, save, and reload running sessions from the savebar modal.
  await page.goto(`${base}/#/config`);
  await page.locator('.quick .chip-btn').filter({ hasText: /^openai-low$/ }).waitFor();
  await page.locator('.quick .chip-btn').filter({ hasText: /^openai-low$/ }).click();
  await page.getByRole('button', { name: /^Save to project/ }).click();
  await page.getByRole('button', { name: 'Reload running (1)…', exact: true }).waitFor({ timeout: 5000 });
  await page.getByRole('button', { name: 'Reload running (1)…', exact: true }).click();
  await page.locator('#modal .ss-run-row').waitFor();
  await page.getByRole('button', { name: 'Reload all (1)', exact: true }).click();
  await page.locator('#modal .badge.completed').getByText('reloaded', { exact: true }).waitFor({ timeout: 5000 });
  await page.locator('#modal a', { hasText: 'Live settings' }).click();

  // 5. Verify session now runs openai-low (gpt-6.1-sol) after reload.
  await tools.locator('.badge.model').getByText('gpt-6.1-sol', { exact: true }).waitFor({ timeout: 5000 });
  await page.locator('.quick .chip-btn.on').getByText('openai-low', { exact: true }).waitFor({ timeout: 5000 });

  // 6. Test the toolbar Reload button + confirmation dialog directly from Chat tab.
  await page.goto(`${base}/#/s/${id}/chat`);
  await tools.locator('#session-reload').waitFor();
  await tools.locator('#session-reload').click();
  await page.locator('.modal.confirm').waitFor();
  await page.locator('.modal.confirm').getByRole('button', { name: 'Reload', exact: true }).click();
  await page.locator('#toasts .toast').filter({ hasText: 'Session reloaded' }).first().waitFor({ timeout: 5000 });

  assert.deepEqual(errors, [], 'the page threw errors: ' + errors.join('; '));
  console.log('ok');
} finally {
  await browser.close();
}
