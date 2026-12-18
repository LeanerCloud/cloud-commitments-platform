/**
 * Tests for the Archera Insurance CTA and education overlay (issue #314).
 *
 * Covers:
 *   - renderArcheraCTA: element structure, discernible name, click handler
 *   - openArcheraPage: education page content, signup link attributes, back button
 *   - closeArcheraPage: hides and clears the container
 *   - openPurchaseModal: CTA is rendered inside #purchase-details
 *   - openCreatePlanModal / openNewPlanModal: CTA is injected once into
 *     #plan-modal; re-opening does not duplicate it
 *   - handleArcheraDeeplink: both legacy and current URL paths open the
 *     single merged page
 */

// The harness registers the module mocks, so it must be imported first.
import {
  buildArcheraContainer,
  buildArcheraOfferContainer,
} from './archera-harness';
import {
  openArcheraPage,
  focusArcheraPageIfOpen,
  closeArcheraPage,
  openArcheraOfferModal,
  closeArcheraOfferModal,
  handleArcheraDeeplink,
  ARCHERA_SIGNUP_URL,
  ARCHERA_PAGE_A_PATH,
  ARCHERA_PAGE_B_PATH,
} from '../archera';

// ---------------------------------------------------------------------------
// Global DOM teardown: prevents stale-node collisions between test suites.
// ---------------------------------------------------------------------------

afterEach(() => {
  ['archera-page-container', 'archera-offer-modal-container'].forEach(id => {
    document.getElementById(id)?.remove();
  });
});

// ---------------------------------------------------------------------------
// Education overlay (single merged page)
// ---------------------------------------------------------------------------

describe('openArcheraPage', () => {
  beforeEach(() => {
    buildArcheraContainer();
  });

  it('sets the document title while open and restores it on close', () => {
    document.title = 'CUDly — Home';
    openArcheraPage();
    expect(document.title).toBe('CUDly — Archera Insurance');
    closeArcheraPage();
    expect(document.title).toBe('CUDly — Home');
  });

  it('keeps the Archera title when routing under a deep-linked overlay resets it', () => {
    document.title = 'CUDly - Cloud Commitment Optimizer';
    openArcheraPage();
    document.title = 'CUDly — Home';
    focusArcheraPageIfOpen();
    expect(document.title).toBe('CUDly — Archera Insurance');
    closeArcheraPage();
    expect(document.title).toBe('CUDly — Home');
  });

  it('makes #archera-page-container visible', () => {
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(false);
  });

  it('renders the "Archera Insurance" heading', () => {
    openArcheraPage();
    const h1 = document.querySelector('#archera-page-container h1');
    expect(h1?.textContent).toBe('Archera Insurance');
  });

  it('contains a "How it works" section with a step list', () => {
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    expect(container.textContent).toContain('How it works');
    const ol = container.querySelector('ol.archera-steps');
    expect(ol).not.toBeNull();
    expect(ol!.querySelectorAll('li').length).toBeGreaterThanOrEqual(3);
  });

  it('contains a "When it makes sense" section', () => {
    openArcheraPage();
    expect(document.getElementById('archera-page-container')!.textContent).toContain(
      'When it makes sense',
    );
  });

  it('contains the Full disclosure paragraph (merged from the old Disclaimers list)', () => {
    openArcheraPage();
    const text = document.getElementById('archera-page-container')!.textContent!;
    expect(text).toContain('Full disclosure:');
    // Key facts from the prior Disclaimers section still surface.
    expect(text).toMatch(/Insurance terms.*set entirely by Archera/i);
    expect(text).toMatch(/no visibility into your Archera/i);
  });

  it('contains a signup link with correct href, target=_blank, and rel=noopener noreferrer', () => {
    openArcheraPage();
    const link = document.querySelector<HTMLAnchorElement>(
      '#archera-page-container a.archera-signup-btn',
    );
    expect(link).not.toBeNull();
    // Literal pin (issue #49): comparing only against the imported constant
    // would pass if ARCHERA_SIGNUP_URL itself drifted to a wrong destination.
    expect(link!.href).toBe('https://www.archera.ai/cudly');
    // And the link is built from the exported constant, not a second copy.
    expect(link!.href).toBe(ARCHERA_SIGNUP_URL);
    expect(link!.target).toBe('_blank');
    expect(link!.rel).toBe('noopener noreferrer');
  });

  it('has a back button that closes the overlay', () => {
    openArcheraPage();
    const back = document.querySelector<HTMLButtonElement>(
      '#archera-page-container .archera-page-back',
    )!;
    expect(back).not.toBeNull();
    back.click();
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
  });

  it('keeps Tab inside the overlay and wraps from last to first focusable', () => {
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    const focusables = Array.from(
      container.querySelectorAll<HTMLElement>('a[href], button:not([disabled])'),
    );
    const last = focusables[focusables.length - 1]!;
    last.focus();
    const ev = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    last.dispatchEvent(ev);
    expect(ev.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(focusables[0]);
  });

  it('closes on Escape and restores focus to the opener', () => {
    document.body.insertAdjacentHTML('beforeend', '<button id="opener">open</button>');
    const opener = document.getElementById('opener')!;
    opener.focus();
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    (document.activeElement as HTMLElement).dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }),
    );
    expect(container.classList.contains('hidden')).toBe(true);
    expect(container.childNodes.length).toBe(0);
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });

  it('rewrites an /archera-insurance URL to /home when dismissed', () => {
    window.history.replaceState(null, '', '/archera-insurance?x=1');
    openArcheraPage();
    closeArcheraPage();
    expect(window.location.pathname).toBe('/home');
    expect(window.location.search).toBe('?x=1');
    window.history.replaceState(null, '', '/');
  });

  it('focusArcheraPageIfOpen pulls focus back into an open overlay that lost it', () => {
    openArcheraPage();
    (document.activeElement as HTMLElement).blur();
    expect(document.activeElement).toBe(document.body);
    focusArcheraPageIfOpen();
    expect(document.activeElement?.classList.contains('archera-page-back')).toBe(true);
  });

  it('names the dialog by an h1 with the id the container references', () => {
    openArcheraPage();
    expect(document.querySelector('#archera-page-container h1')!.id).toBe('archera-page-title');
  });

  it('focusArcheraPageIfOpen leaves focus alone when it is already inside the overlay', () => {
    openArcheraPage();
    const link = document.querySelector<HTMLElement>('#archera-page-container a[href]')!;
    link.focus();
    focusArcheraPageIfOpen();
    expect(document.activeElement).toBe(link);
  });

  it('re-rendering replaces content rather than stacking', () => {
    openArcheraPage();
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    const h1s = container.querySelectorAll('h1');
    expect(h1s.length).toBe(1);
  });
});

// ---------------------------------------------------------------------------
// closeArcheraPage
// ---------------------------------------------------------------------------

describe('closeArcheraPage', () => {
  it('adds .hidden and clears content', () => {
    buildArcheraContainer();
    openArcheraPage();
    closeArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
    expect(container.childNodes.length).toBe(0);
  });
});

// ---------------------------------------------------------------------------
// openArcheraOfferModal (post-action small modal)
// ---------------------------------------------------------------------------

describe('openArcheraOfferModal', () => {
  beforeEach(() => {
    buildArcheraOfferContainer();
    buildArcheraContainer();
  });

  it('makes #archera-offer-modal-container visible', () => {
    openArcheraOfferModal();
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(false);
  });

  it('shows the purchase-context headline by default', () => {
    openArcheraOfferModal();
    const title = document.getElementById('archera-offer-title');
    expect(title?.textContent).toMatch(/commitments?/i);
  });

  it('renders the disclosure line in the modal', () => {
    openArcheraOfferModal();
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.textContent).toMatch(/sponsors/i);
    expect(container.textContent).toMatch(/works fully without/i);
  });

  it('has a "Sign up at Archera" link with correct href, target=_blank, rel=noopener noreferrer', () => {
    openArcheraOfferModal();
    const link = document.querySelector<HTMLAnchorElement>(
      '#archera-offer-modal-container a.archera-offer-signup',
    );
    expect(link).not.toBeNull();
    // Literal pin (issue #49): comparing only against the imported constant
    // would pass if ARCHERA_SIGNUP_URL itself drifted to a wrong destination.
    expect(link!.href).toBe('https://www.archera.ai/cudly');
    // And the link is built from the exported constant, not a second copy.
    expect(link!.href).toBe(ARCHERA_SIGNUP_URL);
    expect(link!.target).toBe('_blank');
    expect(link!.rel).toBe('noopener noreferrer');
  });

  it('has a "No thanks" button that closes the modal', () => {
    openArcheraOfferModal();
    const skip = document.querySelector<HTMLButtonElement>(
      '#archera-offer-modal-container button.archera-offer-skip',
    )!;
    expect(skip.textContent).toMatch(/no thanks/i);
    skip.click();
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
  });

  it('outside-click on the backdrop closes the modal', () => {
    openArcheraOfferModal();
    const backdrop = document.querySelector<HTMLElement>(
      '#archera-offer-modal-container .archera-offer-backdrop',
    )!;
    backdrop.click();
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
  });

  it('ESC key closes the modal and returns focus to the opener', () => {
    const opener = document.createElement('button');
    document.body.appendChild(opener);
    opener.focus();
    openArcheraOfferModal();
    const signup = document.querySelector<HTMLElement>('#archera-offer-modal-container a.archera-offer-signup')!;
    expect(document.activeElement).toBe(signup);
    signup.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
    expect(container.childNodes.length).toBe(0);
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });

  it('ESC closes when focus fell to the panel after a click on non-focusable text', () => {
    openArcheraOfferModal();
    const panel = document.querySelector<HTMLElement>('#archera-offer-modal-container .archera-offer-panel')!;
    expect(panel.getAttribute('tabindex')).toBe('-1');
    panel.focus();
    panel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(document.getElementById('archera-offer-modal-container')!.classList.contains('hidden')).toBe(true);
  });

  it('names the dialog by its title', () => {
    openArcheraOfferModal();
    const panel = document.querySelector<HTMLElement>('#archera-offer-modal-container [role="dialog"]')!;
    expect(panel.getAttribute('aria-modal')).toBe('true');
    expect(panel.getAttribute('aria-labelledby')).toBe('archera-offer-title');
    expect(document.getElementById('archera-offer-title')).not.toBeNull();
  });

  it('re-opening keeps the original opener for focus return', () => {
    const opener = document.createElement('button');
    document.body.appendChild(opener);
    opener.focus();
    openArcheraOfferModal();
    openArcheraOfferModal();
    closeArcheraOfferModal();
    expect(document.activeElement).toBe(opener);
    opener.remove();
  });

  it('Shift+Tab from the summary does not escape the panel (summary is a trap stop)', () => {
    openArcheraOfferModal();
    const container = document.getElementById('archera-offer-modal-container')!;
    const summary = container.querySelector<HTMLElement>('summary')!;
    const skip = container.querySelector<HTMLElement>('button.archera-offer-skip')!;
    // summary precedes the action buttons, so it is the first stop.
    summary.focus();
    const evt = new KeyboardEvent('keydown', { key: 'Tab', shiftKey: true, bubbles: true, cancelable: true });
    summary.dispatchEvent(evt);
    expect(evt.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(container.querySelector('a.archera-offer-signup'));
    expect(skip).not.toBeNull();
  });

  it('"Learn more" is a collapsed drop-down that expands inside the modal', () => {
    openArcheraOfferModal();
    const details = document.querySelector<HTMLDetailsElement>(
      '#archera-offer-modal-container details.archera-offer-learnmore',
    )!;
    expect(details).not.toBeNull();
    // Starts collapsed: open attribute absent, body content is not visible
    // to assistive tech (jsdom doesn't compute layout, but the <details>
    // semantic is what matters).
    expect(details.open).toBe(false);
    // Summary carries the discoverable label.
    const summary = details.querySelector('summary');
    expect(summary?.textContent).toMatch(/learn more/i);
    // Expanding the details surfaces the full education body inline.
    details.open = true;
    const body = details.querySelector('.archera-offer-learnmore-body');
    expect(body).not.toBeNull();
    expect(body!.textContent).toContain('How it works');
    expect(body!.textContent).toContain('When it makes sense');
    expect(body!.textContent).toContain('Full disclosure:');
    // The offer modal itself stays open — the drop-down is inline.
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(false);
  });

  it('re-opening replaces content rather than stacking', () => {
    openArcheraOfferModal();
    openArcheraOfferModal();
    const container = document.getElementById('archera-offer-modal-container')!;
    const panels = container.querySelectorAll('.archera-offer-panel');
    expect(panels.length).toBe(1);
    const title = document.getElementById('archera-offer-title');
    expect(title?.textContent).toMatch(/commitments/i);
  });

  it('re-opening does not stack a second keydown handler', () => {
    const container = document.getElementById('archera-offer-modal-container')!;
    const addSpy = jest.spyOn(container, 'addEventListener');
    try {
      openArcheraOfferModal();
      openArcheraOfferModal();
      const keydowns = addSpy.mock.calls.filter(c => c[0] === 'keydown').length;
      expect(keydowns).toBe(1);
    } finally {
      addSpy.mockRestore();
    }
  });

  it('traps Tab focus inside the panel (Tab from last → first)', () => {
    openArcheraOfferModal();
    const panel = document.querySelector<HTMLElement>(
      '#archera-offer-modal-container .archera-offer-panel',
    )!;
    const focusables = panel.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), summary, [tabindex]:not([tabindex="-1"])',
    );
    expect(focusables.length).toBeGreaterThanOrEqual(2);
    const first = focusables[0]!;
    const last = focusables[focusables.length - 1]!;
    // Focus the last element, then dispatch Tab — focus should wrap to first.
    last.focus();
    expect(document.activeElement).toBe(last);
    const evt = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
    panel.dispatchEvent(evt);
    expect(document.activeElement).toBe(first);
    expect(evt.defaultPrevented).toBe(true);
  });

  it('traps Shift+Tab focus inside the panel (Shift+Tab from first → last)', () => {
    openArcheraOfferModal();
    const panel = document.querySelector<HTMLElement>(
      '#archera-offer-modal-container .archera-offer-panel',
    )!;
    const focusables = panel.querySelectorAll<HTMLElement>(
      'a[href], button:not([disabled]), summary, [tabindex]:not([tabindex="-1"])',
    );
    const first = focusables[0]!;
    const last = focusables[focusables.length - 1]!;
    first.focus();
    expect(document.activeElement).toBe(first);
    const evt = new KeyboardEvent('keydown', { key: 'Tab', shiftKey: true, bubbles: true, cancelable: true });
    panel.dispatchEvent(evt);
    expect(document.activeElement).toBe(last);
    expect(evt.defaultPrevented).toBe(true);
  });
});

// ---------------------------------------------------------------------------
// closeArcheraOfferModal
// ---------------------------------------------------------------------------

describe('closeArcheraOfferModal', () => {
  it('adds .hidden and clears content', () => {
    buildArcheraOfferContainer();
    openArcheraOfferModal();
    closeArcheraOfferModal();
    const container = document.getElementById('archera-offer-modal-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
    expect(container.childNodes.length).toBe(0);
  });
});

// ---------------------------------------------------------------------------
// Transparency disclosure
// ---------------------------------------------------------------------------

describe('transparency disclosure', () => {
  beforeEach(() => {
    buildArcheraContainer();
  });

  it('contains the "CUDly works fully without Archera" fact', () => {
    openArcheraPage();
    const text = document.getElementById('archera-page-container')!.textContent!;
    expect(text).toMatch(/fully without Archera/i);
  });

  it('contains the Archera sponsorship fact', () => {
    openArcheraPage();
    const text = document.getElementById('archera-page-container')!.textContent!;
    expect(text).toMatch(/sponsors/i);
    expect(text).toMatch(/revenue/i);
  });

  it('disclosure is rendered as a "Full disclosure:" paragraph (no heading)', () => {
    openArcheraPage();
    const container = document.getElementById('archera-page-container')!;
    const disclosure = container.querySelector<HTMLParagraphElement>('p.archera-disclosure');
    expect(disclosure).not.toBeNull();
    expect(disclosure!.textContent).toMatch(/Full disclosure:/);
    // Heading-level "Why is CUDly telling me about this?" has been removed
    // along with the duplicate user-interest paragraph (folded into lead).
    expect(container.textContent).not.toMatch(/Why is CUDly telling me about this/i);
  });
});

// ---------------------------------------------------------------------------
// handleArcheraDeeplink
// ---------------------------------------------------------------------------

describe('handleArcheraDeeplink', () => {
  let originalURL: string;
  let originalState: unknown;

  beforeEach(() => {
    originalURL = window.location.href;
    originalState = window.history.state;
    buildArcheraContainer();
  });

  afterEach(() => {
    window.history.replaceState(originalState, '', originalURL);
  });

  it('returns false and does not open overlay for a non-Archera path', () => {
    const url = new URL(window.location.href);
    url.pathname = '/dashboard';
    window.history.replaceState(window.history.state, '', url);
    const result = handleArcheraDeeplink();
    expect(result).toBe(false);
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(true);
  });

  it('returns true and opens the overlay for ARCHERA_PAGE_A_PATH', () => {
    const url = new URL(window.location.href);
    url.pathname = ARCHERA_PAGE_A_PATH;
    window.history.replaceState(window.history.state, '', url);
    const result = handleArcheraDeeplink();
    expect(result).toBe(true);
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(false);
    expect(container.querySelector('h1')?.textContent).toBe('Archera Insurance');
  });

  it('returns true and opens the same overlay for legacy ARCHERA_PAGE_B_PATH', () => {
    const url = new URL(window.location.href);
    url.pathname = ARCHERA_PAGE_B_PATH;
    window.history.replaceState(window.history.state, '', url);
    const result = handleArcheraDeeplink();
    expect(result).toBe(true);
    const container = document.getElementById('archera-page-container')!;
    expect(container.classList.contains('hidden')).toBe(false);
    expect(container.querySelector('h1')?.textContent).toBe('Archera Insurance');
  });
});
