import { setupHtmlDom } from './html-harness';

describe('plan dialog cards', () => {
  beforeEach(setupHtmlDom);

  const card = (title: string): HTMLFieldSetElement => {
    const hit = Array.from(document.querySelectorAll<HTMLFieldSetElement>('#plan-form fieldset.plan-form-card'))
      .find((fs) => fs.querySelector(':scope > legend')?.textContent?.trim().startsWith(title));
    if (!hit) throw new Error(`no card ${title}`);
    return hit;
  };

  test('first four sections are fieldset cards in order', () => {
    const titles = Array.from(document.querySelectorAll('#plan-form fieldset.plan-form-card > legend'))
      .map((l) => l.textContent?.trim().replace(/\s*\*$/, ''));
    expect(titles).toEqual(['Plan', 'Purchase', 'Target accounts', 'Ramp-up schedule']);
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

describe('ramp-up card', () => {
  beforeEach(setupHtmlDom);

  test('is the fourth card and holds the radio row with aria-hidden staircases', () => {
    const legends = Array.from(document.querySelectorAll('#plan-form fieldset.plan-form-card > legend')).map((l) => l.textContent?.trim());
    expect(legends[3]).toBe('Ramp-up schedule');
    const ramp = document.querySelectorAll('#plan-form fieldset.plan-form-card')[3]!;
    const group = ramp.querySelector('[role=radiogroup]')!;
    const radios = Array.from(group.querySelectorAll<HTMLInputElement>('input[type=radio][name=ramp-schedule]'));
    expect(radios.map((r) => r.value)).toEqual(['immediate', 'weekly-25pct', 'monthly-10pct', 'custom']);
    expect(radios.filter((r) => r.checked).map((r) => r.value)).toEqual(['immediate']);
    for (const r of radios) {
      const label = r.closest('label.ramp-option')!;
      expect(label.querySelector('.ramp-label')?.textContent).toBeTruthy();
      expect(label.querySelector('.ramp-desc')?.textContent).toBeTruthy();
      expect(label.querySelector('svg.ramp-stairs')?.getAttribute('aria-hidden')).toBe('true');
    }
    expect(ramp.querySelector('#custom-ramp-config #ramp-step-percent')).not.toBeNull();
    expect(ramp.querySelector('#custom-ramp-config #ramp-interval-days')).not.toBeNull();
  });
});
