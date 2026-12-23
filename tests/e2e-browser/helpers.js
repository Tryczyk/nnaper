import { expect } from '@playwright/test';

export function attachStrictGuards(page) {
  const state = {
    allowOfflineNetworkErrors: false,
    pageErrors: [],
    consoleErrors: [],
    badHttpResponses: []
  };

  page.on('pageerror', (err) => {
    state.pageErrors.push(err?.message || String(err));
  });

  page.on('console', (msg) => {
    if (msg.type() !== 'error') return;
    const text = msg.text();
    // Sprawdzenie sesji gościa zawsze zwraca 401.
    if (msg.location().url.endsWith('/api/auth/me') && text.includes('401')) return;
    if (
      state.allowOfflineNetworkErrors &&
      /Failed to fetch|ERR_INTERNET_DISCONNECTED|net::ERR_FAILED|Offline/i.test(text)
    ) {
      return;
    }
    state.consoleErrors.push(text);
  });

  page.on('response', (res) => {
    const url = res.url();
    const status = res.status();
    if (status < 400) return;
    if (status === 401 && url.endsWith('/api/auth/me')) return;
    // Only fail strictly on our own origin / API endpoints.
    if (!url.startsWith('http://localhost:8080') && !url.startsWith('http://127.0.0.1:8080')) {
      return;
    }
    // Ignore optional live APIs if upstream rate-limits or returns empty outside control
    if (url.includes('/api/live/') && status === 502) {
      return;
    }
    state.badHttpResponses.push(`${status} ${res.request().method()} ${url}`);
  });

  return {
    setOfflineAllowed(val) {
      state.allowOfflineNetworkErrors = Boolean(val);
    },
    assertClean() {
      expect(state.pageErrors, `Uncaught pageerror(s): ${state.pageErrors.join(' | ')}`).toEqual([]);
      expect(state.consoleErrors, `Console error(s): ${state.consoleErrors.join(' | ')}`).toEqual([]);
      expect(state.badHttpResponses, `Unexpected HTTP 4xx/5xx responses: ${state.badHttpResponses.join(' | ')}`).toEqual([]);
    }
  };
}

export async function openAppHome(page) {
  await page.goto('/web/', { waitUntil: 'domcontentloaded' });
  await expect(page.locator('#map')).toBeVisible();
}

// Zwinięty panel jest wysunięty poza ekran, więc isVisible() zwraca dla jego przycisków true.
async function isDrawerOpen(page, selector) {
  return page.locator(selector).evaluate((el) => !el.classList.contains('collapsed'));
}

export async function ensureRightMenuOpen(page) {
  if (await isDrawerOpen(page, '#menu-right')) return;

  const toggleBtn = page.locator('#btn-toggle-menu-right');
  if (await toggleBtn.isVisible()) {
    await toggleBtn.click();
  } else {
    const mobileAccount = page.locator('#mobile-bottom-nav [data-tab="account"]');
    if (await mobileAccount.isVisible()) await mobileAccount.click();
  }
}

export async function ensureLeftMenuOpen(page) {
  if (await isDrawerOpen(page, '#menu')) return;
  const toggleBtn = page.locator('#btn-toggle-menu');
  if (await toggleBtn.isVisible()) {
    await toggleBtn.click();
  } else {
    const mobileLayers = page.locator('#mobile-bottom-nav [data-tab="layers"]');
    if (await mobileLayers.isVisible()) await mobileLayers.click();
  }
}

export async function loginAsTrajtek(page) {
  await ensureRightMenuOpen(page);
  const settingsBtn = page.locator('#btn-open-settings');
  if (await settingsBtn.isVisible()) return;

  await page.fill('#auth-input-login-user', 'Trajtek');
  await page.fill('#auth-input-login-pass', 'trajtek');
  await page.click('.auth-form .auth-btn-primary');
  await expect(settingsBtn).toBeVisible({ timeout: 15_000 });
}

export async function planRouteSzczecinToStargard(page) {
  await page.click('#btn-search-open-planner');
  await expect(page.locator('#route-planner-panel')).toHaveClass(/open/);

  const stop0 = page.locator('#route-planner-stops [data-point-index="0"] input');
  await stop0.fill('Szczecin');
  await stop0.press('Enter');

  const stop1 = page.locator('#route-planner-stops [data-point-index="1"] input');
  await expect(stop1).toBeFocused({ timeout: 12_000 });
  await stop1.fill('Stargard');
  await stop1.press('Enter');

  const simBtn = page.locator('#btn-route-sim-nav');
  await expect(simBtn).toBeEnabled({ timeout: 25_000 });
}
