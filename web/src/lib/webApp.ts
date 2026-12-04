export function setupWebApp(native: boolean): void {
  const display = window.matchMedia('(display-mode: standalone)');
  const update = () => {
    const ios = /iPad|iPhone|iPod/.test(navigator.userAgent) ||
      (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
    const standalone = display.matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;
    document.documentElement.dataset.iosStandalone = String(!native && ios && standalone);
  };
  update();
  display.addEventListener('change', update);

  if (!import.meta.env.PROD || native || !('serviceWorker' in navigator)) return;
  const register = () => {
    void navigator.serviceWorker.register('/sw.js', { updateViaCache: 'none' }).catch(() => {
      // Restricted storage must not prevent the online workspace from opening.
    });
  };
  if (document.readyState === 'complete') register();
  else window.addEventListener('load', register, { once: true });
}
