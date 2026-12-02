import { setupHtmlDom } from './html-harness';

describe('plan dialog cards', () => {
  beforeEach(setupHtmlDom);

  const card = (title: string): HTMLFieldSetElement => {
    const hit = Array.from(document.querySelectorAll<HTMLFieldSetElement>('#plan-form fieldset.plan-form-card'))
      .find((fs) => fs.querySelector(':scope > legend')?.textContent?.trim().startsWith(title));
    if (!hit) throw new Error(`no card ${title}`);
    return hit;
  };

  test('first three sections are fieldset cards in order', () => {
    const titles = Array.from(document.querySelectorAll('#plan-form fieldset.plan-form-card > legend'))
      .map((l) => l.textContent?.trim().replace(/\s*\*$/, ''));
    expect(titles).toEqual(['Plan', 'Purchase', 'Target accounts']);
  });

  test('fields live in their card, in visual order', () => {
    expect(card('Plan').querySelector('#plan-name')).not.toBeNull();
    const purchase = card('Purchase');
    const ids = Array.from(purchase.querySelectorAll('.plan-card-grid select, .plan-card-grid input')).map((e) => e.id);
    expect(ids).toEqual(['plan-provider', 'plan-service', 'plan-term', 'plan-coverage']);
    expect(purchase.querySelector('#plan-filters-notice')).not.toBeNull();
    const accounts = card('Target accounts');
    for (const id of ['plan-account-search', 'plan-accounts-selected', 'plan-accounts-count', 'plan-account-ids']) {
      expect(accounts.querySelector(`#${id}`)).not.toBeNull();
    }
    expect(document.querySelector('#plan-accounts-count')?.getAttribute('aria-live')).toBe('polite');
  });
});
