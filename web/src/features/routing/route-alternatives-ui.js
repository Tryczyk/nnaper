import { escapeHtml } from '../../core/dom.js';

export function clearRouteAlternativesCards(container) {
  if (!container) return;
  container.innerHTML = '';
  container.hidden = true;
}

export function renderRouteAlternativesCards({
  container,
  alternatives,
  activeId,
  onSelect
}) {
  if (!container) return;
  const list = Array.isArray(alternatives) ? alternatives : [];
  container.innerHTML = '';
  if (list.length < 2) {
    container.hidden = true;
    return;
  }

  container.hidden = false;
  const head = document.createElement('div');
  head.className = 'route-alts-title';
  head.textContent = 'Warianty trasy';
  container.appendChild(head);

  const grid = document.createElement('div');
  grid.className = 'route-alts-list';

  list.forEach((alt, idx) => {
    const isActive = activeId ? alt.id === activeId : idx === 0;
    const distKm = ((Number(alt.distance_m) || 0) / 1000).toFixed(1);
    const min = Math.max(1, Math.round((Number(alt.duration_s) || 0) / 60));
    const newKm = ((Number(alt.new_roads_m) || 0) / 1000).toFixed(1);
    const cams = Number(alt.speed_cameras_count || 0);
    const opp = Number(alt.opp_count || 0);
    const bumps = Number(alt.obstacles?.speed_bumps || 0);
    const camMeta = opp > 0
      ? `Fotoradary: ${cams} · OPP: ${opp} · Progi: ${bumps}`
      : `Fotoradary: ${cams} · Progi: ${bumps}`;

    const card = document.createElement('button');
    card.type = 'button';
    card.className = `route-alt-card ${isActive ? 'is-active' : ''}`;
    card.dataset.altId = alt.id || String(idx);
    card.setAttribute('aria-pressed', isActive ? 'true' : 'false');
    card.innerHTML = `
      <div class="route-alt-card-top">
        <span class="route-alt-label">${escapeHtml(alt.label || `Wariant ${idx + 1}`)}</span>
        <span class="route-alt-time">${min} min · ${distKm} km</span>
      </div>
      <div class="route-alt-card-meta">
        <span class="route-alt-new">+${newKm} km nowych (${Math.round(Number(alt.new_roads_percent || 0))}%)</span>
        <span>${camMeta}</span>
      </div>
    `;
    card.addEventListener('click', () => onSelect?.(alt));
    grid.appendChild(card);
  });

  container.appendChild(grid);
}
