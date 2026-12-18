import fs from 'fs';
import { resolve } from 'path';
import { defineConfig } from 'vite';

function nnaperDevAssetsPlugin() {
  const rootDir = import.meta.dirname;
  const assetsDir = resolve(rootDir, 'assets');
  const localConfigPath = resolve(rootDir, 'web/runtime-config.local.js');

  return {
    name: 'nnaper-dev-assets',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const reqPath = (req.url || '').split('?')[0];

        if (reqPath === '/web/runtime-config.local.js' || reqPath === '/runtime-config.local.js') {
          res.setHeader('Content-Type', 'application/javascript; charset=utf-8');
          res.setHeader('Cache-Control', 'no-cache, must-revalidate');
          if (fs.existsSync(localConfigPath)) {
            res.end(fs.readFileSync(localConfigPath, 'utf8'));
            return;
          }
          res.end(
            `window.NNAPER_CONFIG = Object.assign(window.NNAPER_CONFIG || {}, {\n` +
              `  API_BASE_URL: '',\n` +
              `  TILES_BASE_URL: '',\n` +
              `  PHOTON_URL: '/api/geocode',\n` +
              `  PHOTON_BBOX: '',\n` +
              `  PHOTON_SEARCH_LIMIT: 50,\n` +
              `  PMTILES_FILE: '${process.env.PMTILES_FILE || 'poland.pmtiles'}'\n` +
              `});\n`
          );
          return;
        }

        if (reqPath.startsWith('/assets/')) {
          const rel = reqPath.slice('/assets/'.length);
          const candidate = resolve(assetsDir, rel);
          if (candidate.startsWith(assetsDir) && fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
            const ext = candidate.split('.').pop()?.toLowerCase();
            const mime =
              ext === 'svg'
                ? 'image/svg+xml'
                : ext === 'png'
                  ? 'image/png'
                  : ext === 'ico'
                    ? 'image/x-icon'
                    : 'application/octet-stream';
            res.setHeader('Content-Type', mime);
            fs.createReadStream(candidate).pipe(res);
            return;
          }
        }

        next();
      });
    }
  };
}

export default defineConfig({
  root: 'web',
  base: '/web/',
  plugins: [nnaperDevAssetsPlugin()],
  build: {
    outDir: '../dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
    rollupOptions: {
      input: {
        main: resolve(import.meta.dirname, 'web/index.html')
      },
      output: {
        manualChunks(id) {
          if (id.includes('node_modules/maplibre-gl') || id.includes('node_modules/pmtiles')) {
            return 'vendor-map';
          }
          return undefined;
        }
      }
    }
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://localhost:8000',
        changeOrigin: true
      },
      '/osm_data': {
        target: 'http://localhost:8080',
        changeOrigin: true
      }
    }
  }
});
