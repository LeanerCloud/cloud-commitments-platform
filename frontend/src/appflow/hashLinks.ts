import { replaceHistoryUrl } from '../utils';
import { applyExecutionDeepLink } from '../historyflow/deepLink';

let installed = false;

// A native same-document hash jump adds a history entry with no id, which breaks the
// Back/Forward direction tracking in navigation.ts. Every in-app hash link is therefore
// handled here: ones that name an element focus it, ones that name an execution deep link
// rewrite the current entry. Handlers that already preventDefault (purchasing nav) win.
export function installHashLinkGuard(): void {
  if (installed) return;
  installed = true;
  document.addEventListener('click', (e) => {
    if (e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
    const href = (e.target as Element | null)?.closest<HTMLAnchorElement>('a[href^="#"]')?.getAttribute('href');
    if (!href) return;
    e.preventDefault();
    if (href.startsWith('#history?')) {
      replaceHistoryUrl(window.location.pathname + window.location.search + href);
      applyExecutionDeepLink();
      // The hash only carried the id; left in place, every later tab switch would append it.
      replaceHistoryUrl(window.location.pathname + window.location.search);
      return;
    }
    let target: HTMLElement | null = null;
    try {
      target = href.length > 1 ? document.getElementById(decodeURIComponent(href.slice(1))) : null;
    } catch {
      // A malformed escape names no element.
    }
    if (!target) return;
    if (!target.hasAttribute('tabindex')) target.setAttribute('tabindex', '-1');
    target.scrollIntoView({ block: 'start' });
    target.focus({ preventScroll: true });
  });
}
