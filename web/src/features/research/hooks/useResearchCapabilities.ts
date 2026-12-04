import { useEffect, useRef, useState } from 'react';
import { accountAccess } from '../../../lib/accountAccess';
import { fetchResearchCapabilities, type ResearchCapabilities } from '../../../lib/research';
import { isHighProvider, setResearchProvider, type ResearchProvider } from '../../../lib/localModel';
import { getLang, ui } from '../../../i18n';

export function useResearchCapabilities(canResearch: boolean, researchProvider: ResearchProvider) {
  const [capabilities, setCapabilities] = useState<ResearchCapabilities | null>(null);
  const [capabilityError, setCapabilityError] = useState('');
  const [checking, setChecking] = useState(true);
  const capabilitiesController = useRef<AbortController | null>(null);

  // A stored advanced choice the server does not list falls back to the site model (persisted, so chat bodies drop it too); a failed capabilities fetch leaves capabilities null and the choice alone.
  useEffect(() => {
    if (researchProvider === 'kairo-high' && capabilities && !capabilities.serverProviders?.some(isHighProvider)) setResearchProvider('server');
  }, [researchProvider, capabilities]);

  async function checkConnections() {
    const access = accountAccess();
    if (!access.authenticated && !access.preview) { setChecking(false); setCapabilities(null); return; }
    capabilitiesController.current?.abort();
    const controller = new AbortController();
    capabilitiesController.current = controller;
    setChecking(true);
    setCapabilityError('');
    try {
      setCapabilities(await fetchResearchCapabilities(controller.signal));
    } catch (error) {
      if (!controller.signal.aborted)
        setCapabilityError(error instanceof Error ? error.message : ui('暂时无法检查连接。', 'Connections could not be checked.'));
    } finally {
      if (!controller.signal.aborted) setChecking(false);
    }
  }

  useEffect(() => {
    void checkConnections();
    return () => capabilitiesController.current?.abort();
  }, [canResearch]);

  // Agent descriptions are localised by the server, so a language switch asks again; a running research is left alone.
  const capabilitiesLang = useRef(getLang());
  useEffect(() => {
    if (capabilitiesLang.current === getLang()) return;
    capabilitiesLang.current = getLang();
    void checkConnections();
  });

  useEffect(() => {
    const refresh = () => { void checkConnections(); };
    window.addEventListener('kairo-research-provider-change', refresh);
    return () => window.removeEventListener('kairo-research-provider-change', refresh);
  }, [canResearch]);

  // Owner change: the container calls this first and asks again with checkConnections once everything else is reset.
  function reset() {
    capabilitiesController.current?.abort();
    setCapabilities(null);
    setCapabilityError('');
  }

  return { capabilities, capabilityError, checking, checkConnections, reset };
}
