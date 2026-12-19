/**
 * Browser Back/Forward with a dialog open: the dialog closes through its own
 * cleanup before the tab switches, and one that must be acknowledged stays.
 */
import { setPathname } from './navigation-harness';
import { switchTab, initRouter } from '../navigation';
import { openModal, closeModal } from '../modal';
import { confirmDialog } from '../confirmDialog';

const TABS = ['home', 'opportunities', 'plans', 'purchases', 'inventory', 'admin'];
let onClose: jest.Mock;

function buildModal(id: string): HTMLElement {
  const modal = document.createElement('div');
  modal.id = id;
  modal.className = 'hidden';
  const btn = document.createElement('button');
  modal.appendChild(btn);
  document.body.appendChild(modal);
  return modal;
}

// Each call carries a fresh history id, as a real Back to another entry does.
let entryId = 0;
function goBackTo(pathname: string, id = 0): void {
  setPathname(pathname);
  window.dispatchEvent(new PopStateEvent('popstate', { state: { id } }));
}

beforeAll(() => initRouter());

beforeEach(() => {
  document.body.innerHTML = TABS.map(t => `<button class="tab-btn" data-tab="${t}"></button><div id="${t}-tab" class="tab-content"></div>`).join('');
  setPathname('/plans');
  switchTab('plans', { push: false });
  onClose = jest.fn();
});

describe('popstate with an open dialog', () => {
  it('closes the dialog through its onClose, then switches tab', () => {
    const modal = buildModal('plan-modal');
    openModal(modal, { onClose });

    goBackTo('/home');

    expect(modal.classList.contains('hidden')).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(document.getElementById('home-tab')!.classList.contains('active')).toBe(true);
  });

  it('keeps the user in a dialog that must be acknowledged and undoes the history step', () => {
    const modal = buildModal('apikey-modal');
    modal.dataset['requireAck'] = 'true';
    openModal(modal, { onClose });
    const go = jest.spyOn(window.history, 'go').mockImplementation(() => undefined);

    setPathname('/home');
    window.dispatchEvent(new PopStateEvent('popstate', { state: { id: 5 } }));

    expect(modal.classList.contains('hidden')).toBe(false);
    expect(onClose).not.toHaveBeenCalled();
    expect(document.getElementById('plans-tab')!.classList.contains('active')).toBe(true);
    expect(go).toHaveBeenCalledWith(-5);
    go.mockRestore();
  });

  it('stops at the first dialog that must be acknowledged and leaves those beneath open', () => {
    const lower = buildModal('lower-modal');
    openModal(lower, { onClose });
    const upper = buildModal('apikey-modal');
    upper.dataset['requireAck'] = 'true';
    openModal(upper);
    const go = jest.spyOn(window.history, 'go').mockImplementation(() => undefined);

    setPathname('/home');
    window.dispatchEvent(new PopStateEvent('popstate', { state: { id: 3 } }));

    expect(lower.classList.contains('hidden')).toBe(false);
    expect(onClose).not.toHaveBeenCalled();
    go.mockRestore();
    delete upper.dataset['requireAck'];
    closeModal(upper);
    closeModal(lower);
  });
});

describe('popstate with a confirm open over a dialog', () => {
  it('settles the confirm as cancelled, removes it and leaves the action unrun', async () => {
    const modal = buildModal('plan-modal');
    const opener = modal.querySelector('button')!;
    openModal(modal, { onClose });
    opener.focus();
    const action = jest.fn();
    void confirmDialog({ title: 'Disable?', body: 'b' }).then(ok => { if (ok) action(); });

    goBackTo('/home', ++entryId);
    await Promise.resolve();

    expect(document.querySelector('.modal-confirm-backdrop')).toBeNull();
    expect(modal.classList.contains('hidden')).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(action).not.toHaveBeenCalled();
    expect(document.getElementById('home-tab')!.classList.contains('active')).toBe(true);
  });

  it('resolves the confirm false', async () => {
    const result = confirmDialog({ title: 't', body: 'b' });
    goBackTo('/home', ++entryId);
    await expect(result).resolves.toBe(false);
  });

  it('restores focus to the element focused before the confirm opened', () => {
    const trigger = document.createElement('button');
    document.body.appendChild(trigger);
    trigger.focus();
    void confirmDialog({ title: 't', body: 'b' });
    expect(document.activeElement).not.toBe(trigger);
    goBackTo('/home', ++entryId);
    expect(document.activeElement).toBe(trigger);
  });
});
