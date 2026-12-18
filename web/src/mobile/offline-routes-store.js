const DB_NAME = 'nnaper_offline_routes';
const DB_VERSION = 1;
const STORE_ROUTES = 'routes';
const STORE_SESSION = 'active_session';
const ACTIVE_SESSION_KEY = 'current';
const DEFAULT_SESSION_TTL_MS = 12 * 3600 * 1000;

function generateId() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `offrt_${Date.now()}_${Math.random().toString(16).slice(2, 10)}`;
}

function openRoutesDB() {
  if (typeof indexedDB === 'undefined') {
    return Promise.resolve(null);
  }
  return new Promise((resolve, reject) => {
    try {
      const req = indexedDB.open(DB_NAME, DB_VERSION);
      req.onupgradeneeded = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains(STORE_ROUTES)) {
          db.createObjectStore(STORE_ROUTES, { keyPath: 'id' });
        }
        if (!db.objectStoreNames.contains(STORE_SESSION)) {
          db.createObjectStore(STORE_SESSION, { keyPath: 'key' });
        }
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => reject(req.error || new Error('IndexedDB open failed'));
    } catch (err) {
      reject(err);
    }
  });
}

function createMemoryBacking() {
  const routesMap = new Map();
  const sessionMap = new Map();
  const clone = (v) => (typeof structuredClone === 'function' ? structuredClone(v) : JSON.parse(JSON.stringify(v)));
  return {
    async putRoute(r) { routesMap.set(r.id, clone(r)); },
    async deleteRoute(id) { routesMap.delete(id); },
    async getRoute(id) { return routesMap.has(id) ? clone(routesMap.get(id)) : null; },
    async getAllRoutes() {
      return Array.from(routesMap.values()).sort((a, b) => (b.saved_at || 0) - (a.saved_at || 0));
    },
    async putSession(s) { sessionMap.set(ACTIVE_SESSION_KEY, clone({ ...s, key: ACTIVE_SESSION_KEY })); },
    async getSession() { return sessionMap.has(ACTIVE_SESSION_KEY) ? clone(sessionMap.get(ACTIVE_SESSION_KEY)) : null; },
    async deleteSession() { sessionMap.delete(ACTIVE_SESSION_KEY); }
  };
}

function createBackingStore() {
  const fallback = createMemoryBacking();
  let dbPromise = null;
  const getDb = () => {
    if (!dbPromise) dbPromise = openRoutesDB().catch(() => null);
    return dbPromise;
  };

  const runTx = (db, storeName, mode, fn) => new Promise((resolve, reject) => {
    const tx = db.transaction(storeName, mode);
    const req = fn(tx.objectStore(storeName));
    if (mode === 'readonly') {
      req.onsuccess = () => resolve(req.result ?? null);
      req.onerror = () => reject(req.error);
    } else {
      tx.oncomplete = () => resolve();
      tx.onerror = () => reject(tx.error);
    }
  });

  return {
    async putRoute(r) {
      const db = await getDb();
      if (!db) return fallback.putRoute(r);
      return runTx(db, STORE_ROUTES, 'readwrite', (st) => st.put(r));
    },
    async deleteRoute(id) {
      const db = await getDb();
      if (!db) return fallback.deleteRoute(id);
      return runTx(db, STORE_ROUTES, 'readwrite', (st) => st.delete(id));
    },
    async getRoute(id) {
      const db = await getDb();
      if (!db) return fallback.getRoute(id);
      return runTx(db, STORE_ROUTES, 'readonly', (st) => st.get(id));
    },
    async getAllRoutes() {
      const db = await getDb();
      if (!db) return fallback.getAllRoutes();
      const rows = await runTx(db, STORE_ROUTES, 'readonly', (st) => st.getAll());
      return (Array.isArray(rows) ? rows : []).sort((a, b) => (b.saved_at || 0) - (a.saved_at || 0));
    },
    async putSession(s) {
      const db = await getDb();
      if (!db) return fallback.putSession(s);
      return runTx(db, STORE_SESSION, 'readwrite', (st) => st.put({ ...s, key: ACTIVE_SESSION_KEY }));
    },
    async getSession() {
      const db = await getDb();
      if (!db) return fallback.getSession();
      return runTx(db, STORE_SESSION, 'readonly', (st) => st.get(ACTIVE_SESSION_KEY));
    },
    async deleteSession() {
      const db = await getDb();
      if (!db) return fallback.deleteSession();
      return runTx(db, STORE_SESSION, 'readwrite', (st) => st.delete(ACTIVE_SESSION_KEY));
    }
  };
}

export function createOfflineRoutesStore({ maxRoutes = 10 } = {}) {
  const store = createBackingStore();
  const cap = Math.max(1, Number(maxRoutes) || 10);

  async function saveRoute(routeData) {
    if (!routeData || !Array.isArray(routeData.coordinates) || routeData.coordinates.length < 2) {
      throw new Error('Trasa nie zawiera poprawnych współrzędnych do zapisu offline.');
    }
    const pts = Array.isArray(routeData.points) ? routeData.points : [];
    const startLabel = String(routeData.start_label || pts[0]?.name || pts[0]?.display_name || 'Start').slice(0, 80);
    const endLabel = String(routeData.end_label || pts[pts.length - 1]?.name || pts[pts.length - 1]?.display_name || 'Cel').slice(0, 80);
    const record = {
      id: String(routeData.id || generateId()),
      label: String(routeData.label || `${startLabel} -> ${endLabel}`).slice(0, 120),
      start_label: startLabel,
      end_label: endLabel,
      coordinates: routeData.coordinates.map((c) => [Number(c[0]), Number(c[1])]),
      steps: Array.isArray(routeData.steps) ? routeData.steps : [],
      cameras: Array.isArray(routeData.cameras) ? routeData.cameras : [],
      distance_m: Number(routeData.distance_m ?? routeData.distance ?? 0),
      duration_s: Number(routeData.duration_s ?? routeData.duration ?? 0),
      points: pts,
      saved_at: Number(routeData.saved_at) || Date.now()
    };
    await store.putRoute(record);

    const all = await store.getAllRoutes();
    if (all.length > cap) {
      const overflow = all.slice(cap);
      await Promise.all(overflow.map((old) => store.deleteRoute(old.id)));
    }
    return record;
  }

  async function listRoutes() {
    return store.getAllRoutes();
  }

  async function getRoute(id) {
    return id ? store.getRoute(id) : null;
  }

  async function deleteRoute(id) {
    if (!id) return;
    await store.deleteRoute(id);
  }

  async function saveActiveNavSession({ route, simulateMode = false, cameraMode = '3d', savedAt = Date.now() }) {
    if (!route || !Array.isArray(route.coordinates) || route.coordinates.length < 2) return null;
    const pts = Array.isArray(route.points) ? route.points : [];
    const label = `${pts[0]?.name || 'Start'} -> ${pts[pts.length - 1]?.name || 'Cel'}`.slice(0, 120);
    const session = {
      key: ACTIVE_SESSION_KEY,
      label,
      route: {
        coordinates: route.coordinates,
        steps: Array.isArray(route.steps) ? route.steps : [],
        cameras: Array.isArray(route.cameras) ? route.cameras : [],
        distanceM: Number(route.distanceM ?? route.distance_m ?? route.distance ?? 0),
        durationS: Number(route.durationS ?? route.duration_s ?? route.duration ?? 0),
        points: pts
      },
      simulateMode: Boolean(simulateMode),
      cameraMode: cameraMode === '2d' ? '2d' : '3d',
      savedAt: Number(savedAt) || Date.now()
    };
    await store.putSession(session);
    return session;
  }

  async function loadActiveNavSession({ maxAgeMs = DEFAULT_SESSION_TTL_MS } = {}) {
    const sess = await store.getSession();
    if (!sess || !sess.route || !Array.isArray(sess.route.coordinates) || sess.route.coordinates.length < 2) {
      return null;
    }
    if (maxAgeMs > 0 && Date.now() - Number(sess.savedAt || 0) > maxAgeMs) {
      await store.deleteSession();
      return null;
    }
    return sess;
  }

  async function clearActiveNavSession() {
    await store.deleteSession();
  }

  return {
    saveRoute,
    listRoutes,
    getRoute,
    deleteRoute,
    saveActiveNavSession,
    loadActiveNavSession,
    clearActiveNavSession
  };
}

let sharedStore = null;

export function getOfflineRoutesStore() {
  if (!sharedStore) {
    sharedStore = createOfflineRoutesStore();
  }
  return sharedStore;
}

export function resetOfflineRoutesStoreForTests() {
  sharedStore = null;
}
