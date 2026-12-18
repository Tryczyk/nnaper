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
  const searchContainer = document.getElementById('search-container');
  const searchInput = document.getElementById('search-input');
  const suggestionsBox = document.getElementById('search-suggestions');
  const btnSearchSubmit = document.getElementById('btn-search-submit');

  const isMobile = () => window.matchMedia('(max-width: 768px)').matches;
  const isLayersOpen = () => Boolean(menuEl && !menuEl.classList.contains('collapsed') && !menuEl.classList.contains('route-planner-open'));
  const isAccountOpen = () => Boolean(menuRightEl && !menuRightEl.classList.contains('collapsed'));
  const isRouteOpen = () => Boolean(routePanelEl && routePanelEl.classList.contains('active') && !routePanelEl.classList.contains('collapsed'));
  const isLiveOpen = () => Boolean(livePanelEl && livePanelEl.classList.contains('active'));
  const isSearchOpen = () => Boolean(searchContainer && searchContainer.classList.contains('mobile-search-open'));
  const isAnyOverlayOpen = () => isLayersOpen() || isAccountOpen() || isRouteOpen() || isLiveOpen() || isSearchOpen();

  function setSearchOpen(open) {
    const next = Boolean(open && isMobile());
    if (searchContainer) {
      searchContainer.classList.toggle('mobile-search-open', next);
    }
    document.body.classList.toggle('mobile-search-open', next);
    if (next && searchInput) {
      searchInput.focus();
      searchInput.scrollIntoView({ block: 'nearest' });
    } else if (!next && searchInput) {
      searchInput.blur();
      if (suggestionsBox) suggestionsBox.style.display = 'none';
    }
  }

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
    if (keep !== 'search' && isSearchOpen()) {
      setSearchOpen(false);
    }
  }

  function syncUI() {
    if (!isMobile() && isSearchOpen()) {
      setSearchOpen(false);
    }
    const anyDrawerOpen = isLayersOpen() || isAccountOpen() || isRouteOpen() || isLiveOpen();
    if (backdrop) {
      backdrop.classList.toggle('visible', isMobile() && anyDrawerOpen);
      backdrop.setAttribute('aria-hidden', anyDrawerOpen ? 'false' : 'true');
    }
    if (!nav) return;
    nav.querySelectorAll('.mobile-nav-btn[data-mobile-tab]').forEach((btn) => {
      const tab = btn.dataset.mobileTab;
      const active =
        (tab === 'layers' && isLayersOpen()) ||
        (tab === 'search' && isSearchOpen()) ||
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
      const wasOpen = isSearchOpen();
      closeAllDrawers({ keep: 'search' });
      setSearchOpen(!wasOpen);
    }
    syncUI();
  });

  backdrop?.addEventListener('click', () => {
    closeAllDrawers();
    syncUI();
  });

  document.addEventListener('click', (e) => {
    if (!isMobile() || !isSearchOpen()) return;
    if (searchContainer?.contains(e.target) || nav?.contains(e.target)) return;
    setSearchOpen(false);
    syncUI();
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && isMobile() && isSearchOpen()) {
      setSearchOpen(false);
      syncUI();
    }
  });

  suggestionsBox?.addEventListener('click', () => {
    if (!isMobile()) return;
    setTimeout(() => {
      setSearchOpen(false);
      syncUI();
    }, 0);
  });

  btnSearchSubmit?.addEventListener('click', () => {
    if (!isMobile()) return;
    setTimeout(() => {
      if (!suggestionsBox || suggestionsBox.style.display === 'none') {
        setSearchOpen(false);
        syncUI();
      }
    }, 50);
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
  return {
    closeAllDrawers,
    syncUI,
    closeSearch: () => {
      setSearchOpen(false);
      syncUI();
    },
    isAnyOverlayOpen
  };
}
