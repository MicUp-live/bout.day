import { useRef } from 'preact/hooks';
import { bindDialogLightDismiss } from '../../components/dialogLightDismiss.js';

export function ConfirmAction({ label, question, className, onConfirm }) {
  const dialog = useRef(null);
  return (
    <>
      <button type="button" class={className} aria-haspopup="dialog" onClick={() => dialog.current.showModal()}>{label}</button>
      <dialog ref={bindDialogLightDismiss(dialog)} aria-label={question} closedby="any">
        <form method="dialog" class="stack">
          <strong>{question}</strong>
          <div class="row">
            <button type="submit">Cancel</button>
            <button type="submit" class="danger" onClick={onConfirm}>Confirm {label.toLowerCase()}</button>
          </div>
        </form>
      </dialog>
    </>
  );
}
