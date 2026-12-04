import type { CapacitorConfig } from '@capacitor/cli';

const config: CapacitorConfig = {
  appId: process.env.KAIRO_IOS_BUNDLE_ID || 'com.example.kairotrade',
  appName: 'KairoTrade',
  webDir: 'dist',
  // Bundle the application locally; external pages must never inherit the native bridge.
  server: { iosScheme: 'capacitor', hostname: 'localhost' },
  plugins: {
    StatusBar: {
      style: 'DEFAULT',
      backgroundColor: '#000000',
    },
    Keyboard: {
      resize: 'native',
    },
  },
};

export default config;
