// URL rewrites must keep the history entry's id: Back/Forward compare ids to tell the direction.
import { replaceHistoryUrl, stripTokenFromUrl } from '../utils';
import { installHashLinkGuard } from '../appflow/hashLinks';
import { applyExecutionDeepLink } from '../historyflow/deepLink';

jest.mock('../historyflow/deepLink', () => ({ applyExecutionDeepLink: jest.fn() }));

const stateId = (): unknown => (window.history.state as { id?: number } | null)?.id;

describe('replaceHistoryUrl', () => {
  it('changes the URL and keeps the entry state', () => {
    window.history.replaceState({ tab: 'plans', id: 7 }, '', '/plans?x=1#h');
    replaceHistoryUrl('/purchases');
    expect(window.location.pathname).toBe('/purchases');
    expect(stateId()).toBe(7);
  });

  it('leaves a null state null rather than inventing one', () => {
    window.history.replaceState(null, '', '/plans');
    replaceHistoryUrl('/home');
    expect(window.history.state).toBeNull();
  });

  it('is what stripTokenFromUrl uses', () => {
    window.history.replaceState({ id: 4 }, '', '/purchases/approve/x?token=t');
    stripTokenFromUrl();
    expect(window.location.search).toBe('');
    expect(stateId()).toBe(4);
  });
});

describe('in-app hash links', () => {
  const click = (el: Element, init: MouseEventInit = {}): MouseEvent => {
    const ev = new MouseEvent('click', { bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(ev);
    return ev;
  };
  beforeAll(() => {
    Element.prototype.scrollIntoView = jest.fn(); // jsdom has none
    installHashLinkGuard();
  });
  beforeEach(() => {
    document.body.innerHTML = `<a href="#main-content" id="skip">Skip</a><main id="main-content" tabindex="-1"></main>
      <a href="#history?execution=abc" id="retry">Retried</a><a href="#nowhere" id="dead">Dead</a>`;
    window.history.replaceState({ id: 2 }, '', '/purchases');
    (applyExecutionDeepLink as jest.Mock).mockClear();
  });

  it('skip link focuses the main content without a history entry or a hash', () => {
    const length = window.history.length;
    const ev = click(document.getElementById('skip')!);
    expect(ev.defaultPrevented).toBe(true);
    expect(document.activeElement).toBe(document.getElementById('main-content'));
    expect(window.location.hash).toBe('');
    expect(window.history.length).toBe(length);
  });

  it('a retry link runs the deep link on the current entry, keeping its id and leaving no hash', () => {
    const length = window.history.length;
    (applyExecutionDeepLink as jest.Mock).mockImplementation(() => {
      expect(window.location.hash).toBe('#history?execution=abc'); // the deep link reads the id from the hash
      return true;
    });
    expect(click(document.getElementById('retry')!).defaultPrevented).toBe(true);
    expect(window.location.hash).toBe('');
    expect(stateId()).toBe(2);
    expect(window.history.length).toBe(length);
    expect(applyExecutionDeepLink).toHaveBeenCalledTimes(1);
  });

  it('swallows a link to a missing target instead of adding an entry', () => {
    expect(click(document.getElementById('dead')!).defaultPrevented).toBe(true);
    expect(window.location.hash).toBe('');
  });

  it('leaves modified clicks and already-handled clicks alone', () => {
    expect(click(document.getElementById('skip')!, { ctrlKey: true }).defaultPrevented).toBe(false);
    const handled = document.getElementById('dead')!;
    handled.addEventListener('click', e => e.preventDefault());
    click(handled);
    expect(applyExecutionDeepLink).not.toHaveBeenCalled();
  });
});
