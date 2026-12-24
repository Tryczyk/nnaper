import type { CapacitorConfig } from '@capacitor/cli';

const config: CapacitorConfig = {
  appId: 'app.nnaper.mobile',
  appName: 'NNAPER',
  webDir: 'dist-mobile',
  bundledWebRuntime: false,
  server: {
    androidScheme: 'https',
    iosScheme: 'capacitor',
    cleartext: false
  },
  android: {
    allowMixedContent: false,
    captureInput: true,
    // Bez tego Android po ok. 5 minutach w tle wstrzymuje odczyty GPS (wymóg wtyczki background-geolocation).
    useLegacyBridge: true,
    webContentsDebuggingEnabled: false
  },
  ios: {
    contentInset: 'automatic',
    scrollEnabled: true
  },
  plugins: {
    SplashScreen: {
      launchAutoHide: true,
      backgroundColor: '#090d16',
      showSpinner: false
    },
    Keyboard: {
      resize: 'ionic'
    }
  }
};

export default config;
