import { describe, expect, it } from 'vitest';
import { buildSorPopup, formatSorPopupHtml } from '../../web/src/features/live/live-sor-popup.js';

describe('live-sor-popup', () => {
  it('renders hospital wait badge, patient counts and triage stages', () => {
    const html = formatSorPopupHtml({
      name: 'UCK Gdańsk <script>alert(1)</script>',
      department_name: 'Szpitalny Oddział Ratunkowy',
      street: 'ul. Smoluchowskiego',
      house_number: '17',
      postal_code: '80-214',
      city: 'Gdańsk',
      phone: '58 349 22 22',
      wait_label: 'do 90 min',
      wait_color: '#f59e0b',
      data_available: true,
      waiting_for_doctor: 14,
      total_patients: 29,
      triage_stages: JSON.stringify([
        { name: 'Pilny', color: '#f59e0b', wait_text: '45 min', patients: 6 },
        { name: 'Standardowy', color: '#22c55e', wait_text: '90 min', patients: 8 }
      ]),
      updated_at: '2026-12-23T12:00:00Z'
    });

    expect(html).toContain('UCK Gdańsk &lt;script&gt;alert(1)&lt;/script&gt;');
    expect(html).not.toContain('<script>');
    expect(html).toContain('do 90 min');
    expect(html).toContain('#f59e0b');
    expect(html).toContain('>14<');
    expect(html).toContain('>29<');
    expect(html).toContain('Pilny');
    expect(html).toContain('90 min');
    expect(html).toContain('pacjent.gov.pl (TOPSOR)');
  });

  it('handles missing TOPSOR data cleanly and builds DOM node', () => {
    const dom = buildSorPopup({
      name: 'Szpital Powiatowy',
      data_available: false,
      wait_label: 'Brak danych TOPSOR',
      wait_color: 'invalid-color'
    });

    expect(dom.classList.contains('sor-popup')).toBe(true);
    expect(dom.textContent).toContain('Szpital Powiatowy');
    expect(dom.textContent).toContain('nie udostępnia bieżących danych w TOPSOR');
  });
});
