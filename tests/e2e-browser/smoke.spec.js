import { test, expect } from '@playwright/test';
import { attachStrictGuards, ensureLeftMenuOpen, ensureRightMenuOpen, openAppHome } from './helpers.js';

// Działa na pustej bazie (docker-compose.smoke.yml): konto powstaje i znika w ramach testu.
test('@smoke account lifecycle: register, layers, share link, password-protected deletion', async ({ page }) => {
  const guards = attachStrictGuards(page);
  const username = `smoke_${Date.now()}`;
  const password = 'SmokePassword123!';

  const registered = await page.request.post('/api/auth/register', {
    data: { username, password, email: `${username}@example.com`, terms_accepted: true }
  });
  expect(registered.ok()).toBe(true);
  await page.context().clearCookies();

  await openAppHome(page);
  await ensureRightMenuOpen(page);
  await page.fill('#auth-input-login-user', username);
  await page.fill('#auth-input-login-pass', password);
  await page.click('.auth-form .auth-btn-primary');
  await expect(page.locator('#btn-open-settings')).toBeVisible();

  await ensureLeftMenuOpen(page);
  const heatmap = page.waitForResponse((res) => res.url().includes('/api/heatmap/'));
  await page.click('#btn-toggle-heatmap');
  expect((await heatmap).status()).toBeLessThan(300);

  await ensureRightMenuOpen(page);
  await page.click('#btn-open-settings');
  await expect(page.locator('#nnaper-settings-modal')).toBeVisible();
  for (const scope of ['day', 'trip', 'discovery']) {
    await page.selectOption('#share-link-scope', scope);
    const created = page.waitForResponse((res) => res.url().endsWith('/api/share') && res.request().method() === 'POST');
    await page.click('#btn-create-share-link');
    expect((await created).status(), `share link: ${scope}`).toBe(201);
  }
  guards.assertClean();

  const dialogs = [];
  page.on('dialog', (dialog) => {
    dialogs.push(dialog.message());
    return dialog.accept();
  });
  const deletion = () => page.waitForResponse((res) => res.url().endsWith('/api/auth/account'));

  await page.fill('#delete-account-password', 'wrong-password');
  let response = deletion();
  await page.click('#btn-delete-account');
  expect((await response).status()).toBe(403);
  await expect(page.locator('#nnaper-settings-modal')).toBeVisible(); // złe hasło nie wylogowuje

  await page.fill('#delete-account-password', password);
  response = deletion();
  await page.click('#btn-delete-account');
  expect((await response).status()).toBe(200);
  await expect.poll(() => dialogs.at(-1)).toContain('usunięte');
});

test('@smoke legal pages show the configured operator', async ({ page }) => {
  await page.goto('/web/legal/privacy.html');
  await expect(page.locator('[data-legal="name"]').first()).toHaveText('Smoke Operator');
  await expect(page.locator('[data-legal="domain"]').first()).toHaveText('localhost:8080');
});
