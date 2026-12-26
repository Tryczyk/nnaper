const listeners = new Set();
let offset = 0;
let rate = 1;
// Chwila, od której liczy się przyspieszony zegar.
let anchor = 0;

const now = () => anchor + (Date.now() - anchor) * rate + offset;
const notify = () => listeners.forEach((fn) => fn());

/** Zegar mapy: zwykle „teraz”, ale suwak czasu przesuwa go, a lot za ISS może przyspieszyć. */
export const mapTime = {
  now: () => new Date(now()),
  isLive: () => rate === 1 && offset === 0,
  rate: () => rate,

  set(date) {
    rate = 1;
    anchor = 0;
    offset = date.getTime() - Date.now();
    notify();
  },

  setRate(next) {
    if (next === rate) return;
    const current = now();
    rate = next;
    anchor = Date.now();
    offset = current - anchor;
    notify();
  },

  reset() {
    if (this.isLive()) return;
    offset = 0;
    rate = 1;
    anchor = 0;
    notify();
  },

  onChange(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
  }
};
