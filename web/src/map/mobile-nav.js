/**
 * Mobile drawer exclusivity & bottom-navigation controller for viewports <= 768px.
 */
export function initMobileNav({ drawers } = {}) {
  if (typeof window === 'undefined' || typeof document === 'undefined') {
    return { closeAllDrawers: () => {}, syncUI: () => {} };
  }

  const nav = document.getElementById('mobile-bottom-nav');
  const backdrop = document.getElementById('mobile-drawer-backdrop');
  const menuEl = document.getElementById('menu');
  const menuRightEl = document.getElementById('menu-right');
  const routePanelEl = document.getElementById('route-planner-panel');
  const livePanelEl = document.getElementById('live-center-panel');

  const isMobile = () => window.matchMedia('(max-width: 768px)').matches;
  const isLayersOpen = () => Boolean(menuEl && !menuEl.classList.contains('collapsed') && !menuEl.classList.contains('route-planner-open'));
  const isAccountOpen = () => Boolean(menuRightEl && !menuRightEl.classList.contains('collapsed'));
  const isRouteOpen = () => Boolean(routePanelEl && routePanelEl.classList.contains('active') && !routePanelEl.classList.contains('collapsed'));
  const isLiveOpen = () => Boolean(livePanelEl && livePanelEl.classList.contains('active'));

  function closeAllDrawers({ keep = '' } = {}) {
    if (keep !== 'layers' && isLayersOpen()) {
      drawers?.collapseMenu?.();
    }
    if (keep !== 'account' && isAccountOpen()) {
      drawers?.collapseRightMenu?.();
    }
    if (keep !== 'route' && isRouteOpen()) {
      document.getElementById('btn-toggle-route-planner')?.click();
    }
    if (keep !== 'live' && isLiveOpen()) {
      document.getElementById('btn-live-center-close')?.click();
    }
  }

  function syncUI() {
    const anyOpen = isLayersOpen() || isAccountOpen() || isRouteOpen() || isLiveOpen();
    if (backdrop) {
      backdrop.classList.toggle('visible', isMobile() && anyOpen);
      backdrop.setAttribute('aria-hidden', anyOpen ? 'false' : 'true');
    }
    if (!nav) return;
    nav.querySelectorAll('.mobile-nav-btn[data-mobile-tab]').forEach((btn) => {
      const tab = btn.dataset.mobileTab;
      const active =
        (tab === 'layers' && isLayersOpen()) ||
        (tab === 'account' && isAccountOpen()) ||
        (tab === 'route' && isRouteOpen()) ||
        (tab === 'live' && isLiveOpen());
      btn.classList.toggle('active', active);
    });
  }

  nav?.addEventListener('click', (e) => {
    const btn = e.target.closest('.mobile-nav-btn[data-mobile-tab]');
    if (!btn) return;
    const tab = btn.dataset.mobileTab;

    if (tab === 'layers') {
      const wasOpen = isLayersOpen();
      closeAllDrawers();
      if (!wasOpen) drawers?.expandMenu?.();
    } else if (tab === 'account') {
      const wasOpen = isAccountOpen();
      closeAllDrawers();
      if (!wasOpen) drawers?.expandRightMenu?.();
    } else if (tab === 'route') {
      const wasOpen = isRouteOpen();
      closeAllDrawers({ keep: 'route' });
      if (wasOpen) {
        document.getElementById('btn-toggle-route-planner')?.click();
      } else {
        document.getElementById('btn-search-open-planner')?.click();
      }
    } else if (tab === 'live') {
      const wasOpen = isLiveOpen();
      closeAllDrawers({ keep: 'live' });
      if (wasOpen) {
        document.getElementById('btn-live-center-close')?.click();
      } else {
        document.getElementById('btn-search-open-live')?.click();
      }
    } else if (tab === 'search') {
      closeAllDrawers();
      const input = document.getElementById('search-input');
      if (input) {
        input.focus();
        input.scrollIntoView({ block: 'nearest' });
      }
    }
    syncUI();
  });

  backdrop?.addEventListener('click', () => {
    closeAllDrawers();
    syncUI();
  });

  if (typeof MutationObserver !== 'undefined') {
    const obs = new MutationObserver(() => {
      if (isMobile()) syncUI();
    });
    [menuEl, menuRightEl, routePanelEl, livePanelEl].filter(Boolean).forEach((el) => {
      obs.observe(el, { attributes: true, attributeFilter: ['class'] });
    });
    window.addEventListener('resize', syncUI);
  }

  syncUI();
  return { closeAllDrawers, syncUI };
}
