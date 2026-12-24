import { describe, expect, it, vi, beforeEach } from 'vitest';
import {
  buildSecuritySettingsHtml,
  initSecuritySettings
} from '../../web/src/features/auth/security-settings-ui.js';
import { formatSecurityEventType } from '../../web/src/features/auth/settings-lists.jsx';

vi.mock('../../web/src/core/api.js', () => ({
  apiJson: vi.fn(async (url) => {
    if (url.startsWith('/api/auth/security-log')) {
      return {
        events: [
          {
            event_id: 'ev-1',
            event_type: '2fa_enabled',
            ip_address: '127.0.0.1',
            created_at: '2026-12-18T12:00:00Z'
          }
        ]
      };
    }
    if (url === '/api/auth/2fa/setup') {
      return {
        secret: 'JBSWY3DPEHPK3PXP',
        otpauth_uri: 'otpauth://totp/NNAPER:tester?secret=JBSWY3DPEHPK3PXP'
      };
    }
    return { status: 'ok', revoked_count: 1 };
  })
}));

vi.mock('../../web/src/features/auth/session.js', () => ({
  isAuthenticated: () => true,
  getCurrentUser: () => ({ user_id: 'u1', username: 'tester', totp_enabled: false }),
  updateCurrentUser: vi.fn()
}));

describe('security settings UI', () => {
  beforeEach(() => {
    document.body.innerHTML = '';
  });

  it('formats known security event types', () => {
    expect(formatSecurityEventType('password_changed')).toBe('Zmiana hasła');
    expect(formatSecurityEventType('2fa_enabled')).toBe('Włączenie 2FA (TOTP)');
  });

  it('renders password change, 2FA controls, and security log inside modal', async () => {
    const html = buildSecuritySettingsHtml();
    expect(html).toContain('btn-change-password-only');
    expect(html).toContain('btn-2fa-setup');
    expect(html).toContain('settings-security-log-list');

    const modal = document.createElement('div');
    modal.innerHTML = '<div class="settings-modal-body"><div id="settings-sessions-section"></div></div>';
    const sec = initSecuritySettings(modal);
    await sec.refresh();

    expect(modal.querySelector('#settings-security-log-list').textContent).toContain('Włączenie 2FA');
    modal.querySelector('#btn-2fa-setup').click();
    await new Promise((r) => setTimeout(r, 10));
    expect(modal.querySelector('#settings-2fa-secret').value).toBe('JBSWY3DPEHPK3PXP');
  });
});
