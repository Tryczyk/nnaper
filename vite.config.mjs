import fs from 'fs';
import { resolve } from 'path';
import { defineConfig } from 'vite';

function nnaperDevAssetsPlugin() {
  const rootDir = import.meta.dirname;
  const assetsDir = resolve(rootDir, 'assets');
  const glyphsDir = resolve(rootDir, 'glyphs');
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

        if (reqPath.startsWith('/glyphs/')) {
          const rel = decodeURIComponent(reqPath.slice('/glyphs/'.length));
          const candidate = resolve(glyphsDir, rel);
          if (candidate.startsWith(glyphsDir) && fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
            res.setHeader('Content-Type', 'application/x-protobuf');
            fs.createReadStream(candidate).pipe(res);
            return;
          }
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

function nnaperMobileBuildPlugin(rootDir) {
  const assetsDir = resolve(rootDir, 'assets');
  return {
    name: 'nnaper-mobile-build',
    transformIndexHtml(html) {
      return html
        .replace(/href="\/web\/manifest\.webmanifest"/g, 'href="./manifest.webmanifest"')
        .replace(/src="\/web\/runtime-config\.local\.js"/g, 'src="./runtime-config.mobile.js"')
        .replace(/(href|src)="\/assets\//g, '$1="./assets/');
    },
    closeBundle() {
      const outDir = resolve(rootDir, 'dist-mobile');
      const outAssets = resolve(outDir, 'assets');
      fs.mkdirSync(outAssets, { recursive: true });
      for (const name of ['icon.svg', 'icon-192.png', 'icon-512.png']) {
        const src = resolve(assetsDir, name);
        if (fs.existsSync(src)) {
          fs.copyFileSync(src, resolve(outAssets, name));
        }
      }
      fs.writeFileSync(
        resolve(outDir, 'runtime-config.mobile.js'),
        'window.NNAPER_CONFIG = Object.assign(window.NNAPER_CONFIG || {}, {\n  API_BASE_URL: "",\n  TILES_BASE_URL: ""\n});\n',
        'utf8'
      );
    }
  };
}

export default defineConfig(({ mode }) => {
  const isMobile = mode === 'mobile';
  const rootDir = import.meta.dirname;
  const buildPlugins = [nnaperDevAssetsPlugin()];
  if (isMobile) {
    buildPlugins.push(nnaperMobileBuildPlugin(rootDir));
  }
  return {
    root: 'web',
    base: isMobile ? './' : '/web/',
    plugins: buildPlugins,
    build: {
      outDir: isMobile ? '../dist-mobile' : '../dist',
      emptyOutDir: true,
      chunkSizeWarningLimit: 1200,
      rollupOptions: {
        input: {
          main: resolve(rootDir, 'web/index.html')
        },
        output: {
          manualChunks(id) {
            if (id.includes('node_modules/maplibre-gl') || id.includes('node_modules/pmtiles')) {
              return 'vendor-map';
            }
            if (/node_modules\/(react|react-dom|scheduler)\//.test(id)) {
              return 'vendor-react';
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
  };
});
