import { useEffect, useState } from 'react';
import { renderInto } from '../../core/react-root.jsx';
import '../../styles/left-panel-shell.css';

const TABS = [
  { id: 'layers', label: 'Warstwy' },
  { id: 'live', label: 'Live' },
  { id: 'style', label: 'Styl' }
];

export function LeftPanelTabs({ activeTab, onSelect }) {
  return (
    <div className="left-panel-tabs" role="tablist" aria-label="Zakładki lewego panelu">
      {TABS.map((tab) => {
        const isActive = tab.id === activeTab;
        return (
          <button
            key={tab.id}
            type="button"
            role="tab"
            id={`left-tab-${tab.id}`}
            aria-selected={isActive}
            className={`left-panel-tab${isActive ? ' is-active' : ''}`}
            onClick={() => onSelect(tab.id)}
          >
            {tab.label}
          </button>
        );
      })}
    </div>
  );
}

function LeftPanelShellRoot({ styleStudio, drawers }) {
  const [activeTab, setActiveTab] = useState('layers');

  const applyTab = (tabId) => {
    setActiveTab(tabId);
    const menuEl = document.getElementById('menu');
    const livePanel = document.getElementById('live-center-panel');
    const liveCloseBtn = document.getElementById('btn-close-live-center');
    const liveOpenBtn = document.getElementById('btn-open-live-center');
    const groupOverlays = document.getElementById('group-view-overlays');
    const treeEl = document.getElementById('tree-container');

    if (tabId === 'layers') {
      if (styleStudio?.isOpen?.()) styleStudio.close(false);
      if (livePanel?.classList.contains('open')) liveCloseBtn?.click();
      if (groupOverlays) groupOverlays.style.display = '';
      if (treeEl) treeEl.style.display = '';
      if (menuEl?.classList.contains('collapsed')) drawers?.expandMenu?.();
    } else if (tabId === 'style') {
      if (livePanel?.classList.contains('open')) liveCloseBtn?.click();
      if (menuEl?.classList.contains('collapsed')) drawers?.expandMenu?.();
      if (!styleStudio?.isOpen?.()) styleStudio?.open?.();
    } else if (tabId === 'live') {
      if (styleStudio?.isOpen?.()) styleStudio.close(false);
      if (!livePanel?.classList.contains('open')) {
        liveOpenBtn?.click();
      }
    }
  };

  useEffect(() => {
    const livePanel = document.getElementById('live-center-panel');
    const stylePanel = document.getElementById('style-studio-panel');
    if (!livePanel && !stylePanel) return undefined;

    const syncFromDom = () => {
      if (livePanel?.classList.contains('open')) {
        setActiveTab('live');
      } else if (stylePanel && stylePanel.style.display !== 'none') {
        setActiveTab('style');
      } else {
        setActiveTab('layers');
      }
    };

    const observer = new MutationObserver(syncFromDom);
    if (livePanel) observer.observe(livePanel, { attributes: true, attributeFilter: ['class'] });
    if (stylePanel) observer.observe(stylePanel, { attributes: true, attributeFilter: ['style'] });
    return () => observer.disconnect();
  }, []);

  return <LeftPanelTabs activeTab={activeTab} onSelect={applyTab} />;
}

export function initLeftPanelShell({ styleStudio, drawers } = {}) {
  const host = document.getElementById('left-panel-shell-tabs');
  if (!host) return null;
  renderInto(host, <LeftPanelShellRoot styleStudio={styleStudio} drawers={drawers} />);
  return { host };
}
