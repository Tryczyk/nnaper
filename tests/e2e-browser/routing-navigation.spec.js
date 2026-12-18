import { test, expect } from '@playwright/test';
import {
  attachStrictGuards,
  loginAsTrajtek,
  openAppHome,
  planRouteSzczecinToStargard
} from './helpers.js';

test.describe('Routing (local & cross-border) and Navigation HUD', () => {
  test('plans local and cross-border routes via API, runs simulation HUD, turn drawer and theme toggle', async ({ page }) => {
    const guards = attachStrictGuards(page);
    await openAppHome(page);
    await loginAsTrajtek(page);

    // Verify local PL route + cross-border route (Szczecin -> Berlin) via API
    const localRes = await page.request.post('http://localhost:8080/api/route/plan', {
      data: {
        points: [[14.5528, 53.4285], [15.0398, 53.3364]],
        alternatives: true
      }
    });
    expect(localRes.status()).toBe(200);
    const localJson = await localRes.json();
    expect(localJson.coordinates?.length).toBeGreaterThanOrEqual(2);
    expect(localJson.steps?.length).toBeGreaterThan(0);

    const crossRes = await page.request.post('http://localhost:8080/api/route/plan', {
      data: {
        points: [[14.5528, 53.4285], [13.4050, 52.5200]]
      }
    });
    expect(crossRes.status()).toBe(200);
    const crossJson = await crossRes.json();
    expect(crossJson.coordinates?.length).toBeGreaterThanOrEqual(2);
    expect(crossJson.steps?.length).toBeGreaterThan(0);

    // UI route planning + Navigation simulation
    await planRouteSzczecinToStargard(page);
    await page.click('#btn-route-sim-nav');

    const navHud = page.locator('#nav-hud');
    await expect(navHud).toHaveClass(/active/, { timeout: 10_000 });
    await expect(page.locator('#nav-maneuver-text')).toBeVisible();

    // Expand turn list drawer via #nav-top-banner
    await page.click('#nav-top-banner');
    const drawer = page.locator('#nav-turn-list-drawer');
    await expect(drawer).toBeVisible();
    await expect(page.locator('#nav-turn-list-items')).not.toBeEmpty();
    await page.click('#nav-btn-close-turns');
    await expect(drawer).toBeHidden();

    // Toggle HUD theme (Auto / Day / Night)
    const themeBtn = page.locator('#nav-btn-theme');
    const themeBefore = await themeBtn.textContent();
    await themeBtn.click();
    const themeAfter = await themeBtn.textContent();
    expect(themeAfter).not.toBe(themeBefore);

    // Exit navigation HUD
    await page.click('#nav-btn-stop');
    await expect(navHud).not.toHaveClass(/active/);

    guards.assertClean();
  });
});
