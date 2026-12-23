import { escapeHtml } from '../../core/dom.js';

function parseTriageStages(raw) {
  if (Array.isArray(raw)) return raw;
  if (typeof raw === 'string' && raw.trim()) {
    try {
      const parsed = JSON.parse(raw);
      return Array.isArray(parsed) ? parsed : [];
    } catch {
      return [];
    }
  }
  return [];
}

function formatIsoTime(raw) {
  if (!raw) return '';
  try {
    const d = new Date(raw);
    if (Number.isNaN(d.getTime())) return '';
    return d.toLocaleTimeString('pl-PL', { hour: '2-digit', minute: '2-digit' });
  } catch {
    return '';
  }
}

export function formatSorPopupHtml(props = {}) {
  const name = escapeHtml(props.name || 'Szpitalny Oddział Ratunkowy');
  const dept = escapeHtml(props.department_name || '');
  const addressParts = [
    [props.street, props.house_number].filter(Boolean).join(' '),
    [props.postal_code, props.city].filter(Boolean).join(' ')
  ].filter(Boolean);
  const address = escapeHtml(addressParts.join(', '));
  const phone = escapeHtml(props.phone || '');
  const waitLabel = escapeHtml(props.wait_label || 'Brak danych TOPSOR');
  const waitColor = /^#[0-9a-fA-F]{3,8}$/.test(String(props.wait_color || ''))
    ? String(props.wait_color)
    : '#64748b';
  const available = props.data_available === true || props.data_available === 'true';
  const totalPatients = Number.isFinite(Number(props.total_patients)) ? Number(props.total_patients) : 0;
  const waitingForDoctor = Number.isFinite(Number(props.waiting_for_doctor)) ? Number(props.waiting_for_doctor) : 0;
  const stages = parseTriageStages(props.triage_stages);
  const updatedTime = formatIsoTime(props.source_timestamp || props.updated_at);

  const stagesHtml = stages.length > 0
    ? `<div class="sor-triage-list">${stages.map((st) => {
      const stColor = /^#[0-9a-fA-F]{3,8}$/.test(String(st.color || '')) ? String(st.color) : '#64748b';
      const stName = escapeHtml(st.name || 'Triaż');
      const stWait = escapeHtml(st.wait_text || (Number.isFinite(Number(st.wait_min)) && Number(st.wait_min) >= 0 ? `${st.wait_min} min` : '—'));
      const stCount = Number.isFinite(Number(st.patients)) ? `${Number(st.patients)} os.` : '—';
      return `<div class="sor-triage-row">
        <span class="sor-triage-dot" style="background:${stColor}"></span>
        <span class="sor-triage-name">${stName}</span>
        <span class="sor-triage-wait">${stWait}</span>
        <span class="sor-triage-count">${stCount}</span>
      </div>`;
    }).join('')}</div>`
    : `<div class="sor-empty-note">${available ? 'Brak szczegółowego podziału na kategorie triażu.' : 'Placówka nie udostępnia bieżących danych w TOPSOR.'}</div>`;

  return `
    <div class="live-popup sor-popup">
      <div class="live-popup-header">
        <span class="live-popup-badge" style="background:${waitColor}">${waitLabel}</span>
        <strong class="live-popup-title">${name}</strong>
      </div>
      ${dept ? `<div class="sor-dept">${dept}</div>` : ''}
      ${address ? `<div class="sor-meta">${address}</div>` : ''}
      ${phone ? `<div class="sor-meta">Tel.: ${phone}</div>` : ''}
      <div class="sor-kpi-grid">
        <div class="sor-kpi-box">
          <span class="sor-kpi-val">${available ? waitingForDoctor : '—'}</span>
          <span class="sor-kpi-lbl">Czeka na lekarza</span>
        </div>
        <div class="sor-kpi-box">
          <span class="sor-kpi-val">${available ? totalPatients : '—'}</span>
          <span class="sor-kpi-lbl">Łącznie na SOR</span>
        </div>
      </div>
      ${stagesHtml}
      <div class="sor-footer">
        <span>Źródło: pacjent.gov.pl (TOPSOR)</span>
        ${updatedTime ? `<span>Aktualizacja: ${escapeHtml(updatedTime)}</span>` : ''}
      </div>
    </div>
  `;
}

export function buildSorPopup(props) {
  const wrap = document.createElement('div');
  wrap.innerHTML = formatSorPopupHtml(props);
  return wrap.firstElementChild || wrap;
}
