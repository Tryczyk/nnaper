const SVG_PROPS = 'width="28" height="28" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"';

export function getManeuverIconSvg(maneuver) {
  switch (maneuver) {
    case 'depart':
    case 'straight':
      return `<svg ${SVG_PROPS}><line x1="12" y1="19" x2="12" y2="5"/><polyline points="7 10 12 5 17 10"/></svg>`;
    case 'slight_right':
      return `<svg ${SVG_PROPS}><path d="M9 19V11l6-6"/><polyline points="10 5 15 5 15 10"/></svg>`;
    case 'right':
      return `<svg ${SVG_PROPS}><path d="M7 19V11a2 2 0 0 1 2-2h9"/><polyline points="14 5 18 9 14 13"/></svg>`;
    case 'sharp_right':
      return `<svg ${SVG_PROPS}><path d="M7 19V8l9 9"/><polyline points="11 17 16 17 16 12"/></svg>`;
    case 'slight_left':
      return `<svg ${SVG_PROPS}><path d="M15 19V11L9 5"/><polyline points="14 5 9 5 9 10"/></svg>`;
    case 'left':
      return `<svg ${SVG_PROPS}><path d="M17 19V11a2 2 0 0 0-2-2H6"/><polyline points="10 5 6 9 10 13"/></svg>`;
    case 'sharp_left':
      return `<svg ${SVG_PROPS}><path d="M17 19V8l-9 9"/><polyline points="13 17 8 17 8 12"/></svg>`;
    case 'uturn':
      return `<svg ${SVG_PROPS}><path d="M16 19V9a4 4 0 0 0-8 0v8"/><polyline points="4 13 8 17 12 13"/></svg>`;
    case 'roundabout':
      return `<svg ${SVG_PROPS}><circle cx="12" cy="11" r="4.5"/><line x1="12" y1="20" x2="12" y2="15.5"/><path d="M16.5 11H20"/><polyline points="17.5 8.5 20 11 17.5 13.5"/></svg>`;
    case 'arrive':
      return `<svg ${SVG_PROPS}><path d="M12 22s7-6.2 7-12a7 7 0 1 0-14 0c0 5.8 7 12 7 12z"/><circle cx="12" cy="10" r="2.5"/></svg>`;
    default:
      return `<svg ${SVG_PROPS}><line x1="12" y1="19" x2="12" y2="5"/><polyline points="7 10 12 5 17 10"/></svg>`;
  }
}

export function getVoiceIconSvg(muted) {
  if (muted) {
    return '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><line x1="23" y1="9" x2="17" y2="15"/><line x1="17" y1="9" x2="23" y2="15"/></svg>';
  }
  return '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/><path d="M15.54 8.46a5 5 0 0 1 0 7.07"/><path d="M19.07 4.93a10 10 0 0 1 0 14.14"/></svg>';
}
