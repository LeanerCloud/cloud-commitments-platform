/**
 * Reusable confirmation dialog that replaces native window.confirm() for
 * destructive or cascading actions. Returns a promise that resolves true
 * on confirm and false on cancel / ESC / backdrop click.
 *
 * Rendered as a centred modal with backdrop, ESC cancels, focus-trap
 * keeps Tab and Shift+Tab inside the dialog. The `destructive: true` flag
 * renders the confirm button in the destructive variant so users see red
 * before they click a deletion.
 *
 * Initial focus lands on the safe action (Cancel) for destructive dialogs
 * and for any dialog that passes `initialFocus: 'cancel'` (money-moving
 * confirms), so a reflex Enter never executes the action. The dialog is
 * named by its title (aria-labelledby) and described by its body
 * (aria-describedby).
 */

import { FOCUSABLE_SELECTOR } from './modal';
import { createIcon } from './icons';

let dialogSeq = 0;

// Open confirms, so browser Back can cancel them before the page changes beneath.
const openConfirms = new Set<() => void>();

/** Cancel every open confirm (each resolves false); true if any was open. */
export function dismissOpenConfirms(): boolean {
  const open = [...openConfirms];
  open.forEach(cancel => cancel());
  return open.length > 0;
}

export interface ConfirmDialogOptions {
  title: string;
  body: string | HTMLElement;
  confirmLabel?: string;
  cancelLabel?: string;
  destructive?: boolean;
  // When true, hides the left dismiss button. Useful when the natural
  // dismiss label ("Cancel") would collide with the confirm action (e.g.
  // confirming a purchase cancellation — you'd end up with two buttons
  // both labelled "Cancel"). Users can still dismiss via the close-X,
  // ESC, or a backdrop click.
  hideCancelButton?: boolean;
  // Which control receives focus on open. Defaults to 'cancel' for
  // destructive dialogs and 'confirm' otherwise. Pass 'cancel' for
  // dialogs that move money so Enter cannot execute by reflex. With
  // hideCancelButton the safe target is the close-X. Ignored when
  // requireText is set (focus lands on the phrase input).
  initialFocus?: 'cancel' | 'confirm';
  // When set, renders a labelled text input and keeps Confirm disabled
  // until input.value.trim() === requireText (exact, case-sensitive).
  requireText?: string;
  // Optional prompt label shown above the requireText input.
  requireTextLabel?: string;
}

export function confirmDialog(opts: ConfirmDialogOptions): Promise<boolean> {
  return new Promise((resolve) => {
    const backdrop = document.createElement('div');
    backdrop.className = 'modal-confirm-backdrop';
    backdrop.setAttribute('role', 'dialog');
    backdrop.setAttribute('aria-modal', 'true');
    const seq = ++dialogSeq;
    const titleId = `modal-confirm-title-${seq}`;
    const bodyId = `modal-confirm-body-${seq}`;
    backdrop.setAttribute('aria-labelledby', titleId);
    backdrop.setAttribute('aria-describedby', bodyId);

    const dialog = document.createElement('div');
    dialog.className = 'modal-confirm';

    // Close-X in the top-right corner — always present so any dialog can
    // be dismissed without relying on the left action button. This is
    // what makes `hideCancelButton: true` a viable option for callers
    // whose confirm action would otherwise fight the dismiss label.
    const closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'modal-confirm-close';
    closeBtn.setAttribute('aria-label', 'Close');
    closeBtn.appendChild(createIcon('x'));
    dialog.appendChild(closeBtn);

    const titleEl = document.createElement('h3');
    titleEl.id = titleId;
    titleEl.className = 'modal-confirm-title';
    titleEl.textContent = opts.title;
    dialog.appendChild(titleEl);

    const bodyEl = document.createElement('div');
    bodyEl.id = bodyId;
    bodyEl.className = 'modal-confirm-body';
    if (typeof opts.body === 'string') {
      bodyEl.textContent = opts.body;
    } else {
      bodyEl.appendChild(opts.body);
    }
    dialog.appendChild(bodyEl);

    const requiredPhrase = opts.requireText?.trim() ?? '';
    let requireInput: HTMLInputElement | null = null;
    if (requiredPhrase) {
      const inputId = `modal-confirm-require-${seq}`;
      const statusId = `modal-confirm-require-status-${seq}`;

      const field = document.createElement('div');
      field.className = 'modal-confirm-require-text';

      const label = document.createElement('label');
      label.htmlFor = inputId;
      label.className = 'modal-confirm-require-label';
      if (opts.requireTextLabel) {
        label.textContent = opts.requireTextLabel;
      } else {
        label.append('Type ');
        const code = document.createElement('code');
        code.textContent = requiredPhrase;
        label.append(code, ' to confirm:');
      }

      requireInput = document.createElement('input');
      requireInput.type = 'text';
      requireInput.id = inputId;
      requireInput.className = 'modal-confirm-require-input';
      requireInput.setAttribute('autocomplete', 'off');
      requireInput.setAttribute('aria-describedby', statusId);

      const status = document.createElement('div');
      status.id = statusId;
      status.className = 'modal-confirm-require-status';
      status.setAttribute('aria-live', 'polite');

      field.append(label, requireInput, status);
      dialog.appendChild(field);
    }

    const actions = document.createElement('div');
    actions.className = 'modal-confirm-actions';

    const hideCancel = opts.hideCancelButton === true;
    const cancelBtn = document.createElement('button');
    cancelBtn.type = 'button';
    cancelBtn.className = 'btn btn-secondary';
    cancelBtn.textContent = opts.cancelLabel ?? 'Cancel';

    const confirmBtn = document.createElement('button');
    confirmBtn.type = 'button';
    confirmBtn.className = opts.destructive ? 'btn btn-destructive' : 'btn btn-primary';
    confirmBtn.textContent = opts.confirmLabel ?? 'Confirm';

    if (requireInput && requiredPhrase) {
      const status = dialog.querySelector<HTMLElement>('.modal-confirm-require-status');
      confirmBtn.disabled = true;
      const syncMatch = (): void => {
        const typed = requireInput!.value.trim();
        const matches = typed === requiredPhrase;
        confirmBtn.disabled = !matches;
        if (status) {
          status.textContent = typed.length > 0 && !matches
            ? `Does not match "${requiredPhrase}" (case-sensitive).`
            : '';
        }
      };
      requireInput.addEventListener('input', syncMatch);
    }

    if (!hideCancel) {
      actions.appendChild(cancelBtn);
    }
    actions.appendChild(confirmBtn);
    dialog.appendChild(actions);
    backdrop.appendChild(dialog);
    document.body.appendChild(backdrop);

    const previousActive = document.activeElement as HTMLElement | null;
    if (requireInput) {
      requireInput.focus();
    } else {
      const focusSafe = (opts.initialFocus ?? (opts.destructive ? 'cancel' : 'confirm')) === 'cancel';
      (focusSafe ? (hideCancel ? closeBtn : cancelBtn) : confirmBtn).focus();
    }

    let settled = false;
    const settle = (value: boolean): void => {
      if (settled) return;
      settled = true;
      openConfirms.delete(cancel);
      document.removeEventListener('keydown', onKey, true);
      backdrop.remove();
      if (previousActive && typeof previousActive.focus === 'function') {
        previousActive.focus();
      }
      resolve(value);
    };

    const cancel = (): void => settle(false);
    openConfirms.add(cancel);

    const onKey = (e: KeyboardEvent): void => {
      if (e.key === 'Escape') {
        e.preventDefault();
        settle(false);
      } else if (e.key === 'Tab') {
        // Focus trap: cycle over every focusable the dialog rendered (close-X,
        // any inputs in a caller-supplied body, then the action buttons), in
        // DOM order.
        e.preventDefault();
        const cycle = Array.from(dialog.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
        const idx = cycle.indexOf(document.activeElement as HTMLElement);
        const step = e.shiftKey ? -1 : 1;
        const next = cycle[(idx + step + cycle.length) % cycle.length] ?? confirmBtn;
        next.focus();
      }
    };

    closeBtn.addEventListener('click', () => settle(false));
    cancelBtn.addEventListener('click', () => settle(false));
    confirmBtn.addEventListener('click', () => {
      if (confirmBtn.disabled) return;
      settle(true);
    });
    backdrop.addEventListener('click', (e) => {
      if (e.target === backdrop) settle(false);
    });
    document.addEventListener('keydown', onKey, true);
  });
}
