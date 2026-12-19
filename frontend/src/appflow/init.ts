import * as api from '../api';
import * as state from '../state';
import type { User } from '../api';
import { showLoginModal, showAdminSetupModal, showResetPasswordModal, updateUserUI } from '../auth';
import { switchTab, setActiveNav, applyTabFromPath, initRouter, canonicalTabPath } from '../navigation';
import { restorePlanDraft } from '../plans';
import { handlePurchaseDeeplink } from '../purchases-deeplink';
import { handleRIExchangeDeeplink } from '../riexchange-deeplink';
import { handleArcheraDeeplink, focusArcheraPageIfOpen } from '../archera';
import { renderInitError } from '../init-error';
import { stripTokenFromUrl } from '../utils';
import { setupEventListeners } from './events';
import { installHashLinkGuard } from './hashLinks';

function describePublicInfoFailure(err: unknown): string {
  const status = (err as { status?: unknown } | null)?.status;
  const detail = typeof status === 'number' && status > 0 ? ` (HTTP ${status})` : '';
  return `Could not reach the CUDly API${detail}. Sign-in may fail until it is available again.`;
}

/**
 * Initialize app
 */
export async function init(): Promise<void> {
  installHashLinkGuard(); // before auth: the login screen has the skip link too
  try {
    await initApp();
  } finally {
    // index.html hides the shell until auth state is known; clear it on every
    // exit path (signed in, signed out, init error) so it is never left blank.
    document.body.classList.remove('auth-pending');
    focusArcheraPageIfOpen();
  }
}

async function initApp(): Promise<void> {
  api.initAuth();

  // Check if this is a password reset or invite link. Must be scoped to the
  // /reset-password path specifically: legacy purchase or RI-exchange
  // deep-links can still carry a `token` param and would otherwise hijack
  // into the reset-password modal. Prefer `#token=` in the fragment (never
  // sent to the server); `?token=` remains as a 30-day fallback for old
  // emails. Strip the token from the URL immediately before probing status
  // or rendering so legacy query tokens never leak in Referer headers.
  if (window.location.pathname.replace(/\/+$/, '') === '/reset-password') {
    const hashParams = new URLSearchParams(window.location.hash.replace(/^#/, ''));
    const urlParams = new URLSearchParams(window.location.search);
    const resetToken = hashParams.get('token') || urlParams.get('token');
    if (resetToken) {
      stripTokenFromUrl();
      await showResetPasswordModal(resetToken);
      return;
    }
  }

  // The server-rendered markup marks Home active; correct it from the URL
  // now instead of after the async fetches below.
  setActiveNav(applyTabFromPath());

  let restored: User | null;
  try {
    restored = await api.getCurrentUser();
  } catch (error) {
    const err = error as { status?: number; message?: string };
    // Deliberate: an unreachable API shows the init error page here, not the
    // login form with a notice; only a 401 means "signed out".
    if (err.status !== 401 && !err.message?.includes('Unauthorized')) {
      console.error('Init error:', error);
      renderInitError(error);
      return;
    }
    restored = null;
  }

  if (!restored) {
    let notice: string | undefined;
    try {
      const publicInfo = await api.getPublicInfo();
      if (!publicInfo.admin_exists) {
        // api_key_secret_url is no longer served on the unauthenticated
        // /api/info endpoint (#633). The admin setup modal works without
        // the hint — the deployer can find the secret in the AWS console.
        await showAdminSetupModal(undefined);
        return;
      }
    } catch (err) {
      // getPublicInfo throws on a non-OK response, so an unreachable API
      // lands on the login form with the failure named, rather than on the
      // first-run setup screen asserting that no admin exists.
      console.error('Failed to load /api/info:', err);
      notice = describePublicInfoFailure(err);
    }
    await showLoginModal(notice);
    return;
  }

  try {
    const user = restored;
    state.setCurrentUser(user);

    // Fetch the effective permission set from /api/auth/me/permissions
    // (issue #917) and merge it onto the user state so canAccess() can
    // consult the real group-derived set instead of blocking non-admins.
    // Best-effort: a failure here must not prevent the app from loading.
    try {
      const permsResp = await api.getUserPermissions();
      const updatedUser = state.getCurrentUser();
      if (updatedUser) {
        state.setCurrentUser({ ...updatedUser, effectivePermissions: permsResp.permissions });
      }
    } catch (permErr) {
      console.warn('Failed to fetch effective permissions, using fallback gating:', permErr);
    }

    initRouter();
    // Deep-link check BEFORE tab routing: the path /purchases/{approve,
    // cancel}/:id?token=… isn't a tab — it's a one-shot action landing
    // page from the approval email. handlePurchaseDeeplink runs the
    // confirm+POST flow, replaces the URL with /purchases, then falls
    // through so the user lands on the Purchases tab with their action's
    // outcome rendered as a toast.
    await handlePurchaseDeeplink();
    // Same one-shot pattern for the RI-exchange approval email's
    // /inventory/ri-exchange/{approve,reject}/:id?token=… links (#579): confirm,
    // POST, then land on /inventory/ri-exchange.
    await handleRIExchangeDeeplink();
    // Archera education deep-links (/archera-insurance, /archera-insurance/
    // how-it-works) open the overlay panel on top of the dashboard. Normal
    // tab routing still runs underneath so the app is fully functional.
    const archeraOpen = handleArcheraDeeplink();
    const target = applyTabFromPath();
    // switchTab below re-reads the sub-tab from the URL, so this rewrite must
    // keep the segment of a deep-linked /inventory/<subtab> or /admin/<subtab>.
    // An open Archera overlay keeps its /archera-insurance URL so a reload
    // lands on it again; closeArcheraPage rewrites the URL when it is dismissed.
    if (!archeraOpen) {
      // eslint-disable-next-line no-restricted-syntax -- sets the entry's id and tab, the one writer that is not a plain URL rewrite
      window.history.replaceState(
        // Keep this entry's id across a reload: Back/Forward compare ids to tell the direction.
        { tab: target, id: (window.history.state as { id?: number } | null)?.id ?? 0 },
        '',
        canonicalTabPath(target) + window.location.search + window.location.hash,
      );
    }
    switchTab(target, { push: false });
    setupEventListeners();
    updateUserUI();
    // A plan form left open when the session expired comes back after sign-in (#1735).
    // Not awaited: it never throws and must not delay or fail init.
    void restorePlanDraft(() => applyTabFromPath() === 'plans');
  } catch (error) {
    console.error('Init error:', error);
    const err = error as { status?: number; message?: string };
    if (err.status === 401 || err.message?.includes('Unauthorized')) {
      await showLoginModal();
      return;
    }
    // Anything else would leave the pre-rendered Home markup on screen with
    // no listeners bound, under whatever URL was requested (#206).
    renderInitError(error);
  }
}
