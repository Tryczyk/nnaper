import { test, expect } from '@playwright/test';
import { attachStrictGuards, ensureLeftMenuOpen, loginAsTrajtek, openAppHome } from './helpers.js';

test.describe('Map layers (Heatmap and Fog of War)', () => {
  test('toggles Heatmap and Fog of War layers with HTTP 200 tiles', async ({ page }) => {
    const guards = attachStrictGuards(page);
    await openAppHome(page);
    await loginAsTrajtek(page);
    await ensureLeftMenuOpen(page);

    // Heatmap toggle
    const heatBtn = page.locator('#btn-toggle-heatmap');
    await expect(heatBtn).toBeVisible();
    const heatRespPromise = page.waitForResponse(
      (res) => res.url().includes('/api/heatmap/') && res.status() === 200,
      { timeout: 15_000 }
    );
    await heatBtn.click();
    const heatResp = await heatRespPromise;
    expect(heatResp.status()).toBe(200);

    // Disable Heatmap before testing Fog of War
    await heatBtn.click();

    // Fog of War toggle
    const fogBtn = page.locator('#btn-toggle-fog');
    await expect(fogBtn).toBeVisible();
    const fogRespPromise = page.waitForResponse(
      (res) => res.url().includes('/api/fog/tiles/') && res.status() === 200,
      { timeout: 15_000 }
    );
    await fogBtn.click();
    const fogResp = await fogRespPromise;
    expect(fogResp.status()).toBe(200);

    await fogBtn.click();
    guards.assertClean();
  });
});
