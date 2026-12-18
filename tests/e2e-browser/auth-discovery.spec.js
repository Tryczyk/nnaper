import { test, expect } from '@playwright/test';
import { attachStrictGuards, loginAsTrajtek, openAppHome } from './helpers.js';

test.describe('Auth, profiles, Discovery and Settings', () => {
  test('logs in as Trajtek, switches profile, opens Discovery and exports segments, opens Settings sections', async ({ page }) => {
    const guards = attachStrictGuards(page);
    await openAppHome(page);
    await loginAsTrajtek(page);

    // Profile selector populated with user profiles
    const profSelect = page.locator('.auth-profiles-select');
    await expect(profSelect).toBeVisible();
    const options = await profSelect.locator('option').all();
    expect(options.length).toBeGreaterThanOrEqual(2);
    const secondVal = await options[1].getAttribute('value');
    if (secondVal) {
      await profSelect.selectOption(secondVal);
    }

    // Open Discovery modal and verify overview + segment export (HTTP 200)
    await page.click('#btn-open-discovery-stats');
    const modal = page.locator('#discovery-stats-modal');
    await expect(modal).toBeVisible();
    await expect(page.locator('#discovery-summary-card')).not.toBeEmpty({ timeout: 15_000 });

    const exportPromise = page.waitForResponse((res) =>
      res.url().includes('/api/discovery/export-segments') && res.request().method() === 'GET'
    );
    await page.click('#btn-discovery-export');
    const exportRes = await exportPromise;
    expect(exportRes.status()).toBe(200);

    await page.click('#btn-close-discovery');
    await expect(modal).toBeHidden();

    // Open Settings modal and check privacy zones, share links, 2FA, security log sections
    await page.click('#btn-open-settings');
    await expect(page.locator('#nnaper-settings-modal')).toBeVisible();
    await expect(page.locator('#settings-privacy-zones-section')).toBeVisible();
    await expect(page.locator('#settings-share-links-section')).toBeVisible();
    await expect(page.locator('#settings-2fa-status')).toBeVisible();
    await expect(page.locator('#settings-security-log-list')).toBeVisible();
    await page.click('#btn-close-settings-modal');

    guards.assertClean();
  });
});
