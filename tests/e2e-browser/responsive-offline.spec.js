import { test, expect } from '@playwright/test';
import {
  attachStrictGuards,
  openAppHome,
  planRouteSzczecinToStargard
} from './helpers.js';

const VIEWPORTS = [
  { name: 'desktop', width: 1280, height: 800, mobile: false },
  { name: 'mobile-360', width: 360, height: 740, mobile: true },
  { name: 'mobile-390', width: 390, height: 844, mobile: true },
  { name: 'landscape-844', width: 844, height: 390, mobile: true }
];

test.describe('Responsive viewports and Offline mode resilience', () => {
  for (const vp of VIEWPORTS) {
    test(`@smoke layout fits without horizontal overflow at ${vp.name} (${vp.width}x${vp.height})`, async ({ page }) => {
      const guards = attachStrictGuards(page);
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await openAppHome(page);

      const overflowCheck = await page.evaluate(() => ({
        scrollWidth: document.documentElement.scrollWidth,
        innerWidth: window.innerWidth
      }));
      expect(overflowCheck.scrollWidth).toBeLessThanOrEqual(overflowCheck.innerWidth);

      if (vp.mobile) {
        const minTouchHeight = await page.evaluate(() => {
          const btns = Array.from(document.querySelectorAll('#mobile-bottom-nav button, #btn-search-submit, #btn-search-open-planner'))
            .filter((el) => el.offsetParent !== null);
          return btns.map((el) => ({ id: el.id || el.className, height: el.getBoundingClientRect().height }));
        });
        expect(minTouchHeight.length).toBeGreaterThan(0);
        for (const item of minTouchHeight) {
          expect(item.height, `Touch target ${item.id} too small: ${item.height}px`).toBeGreaterThanOrEqual(44);
        }
      }

      guards.assertClean();
    });
  }

  test('handles real offline toggle during active navigation simulation and recovers online', async ({ page, context }) => {
    const guards = attachStrictGuards(page);
    await page.setViewportSize({ width: 390, height: 844 });
    await openAppHome(page);
    await planRouteSzczecinToStargard(page);

    await page.click('#btn-route-sim-nav');
    const navHud = page.locator('#nav-hud');
    await expect(navHud).toHaveClass(/active/, { timeout: 10_000 });

    // Switch browser context offline
    guards.setOfflineAllowed(true);
    await context.setOffline(true);
    await page.evaluate(() => window.dispatchEvent(new Event('offline')));

    const pill = page.locator('#network-status-pill');
    await expect(pill).toBeVisible({ timeout: 5_000 });
    await expect(pill).toContainText('Offline');

    // Navigation HUD continues running smoothly offline
    await page.waitForTimeout(1000);
    await expect(navHud).toHaveClass(/active/);

    // Recover online
    await context.setOffline(false);
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    guards.setOfflineAllowed(false);

    await expect(pill).toHaveAttribute('data-online', 'true', { timeout: 5_000 });

    await page.click('#nav-btn-stop');
    guards.assertClean();
  });
});
