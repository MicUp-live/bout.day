import { useId, useRef } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { bindDialogLightDismiss } from './dialogLightDismiss.js';
import {
  actionLabel,
  activeBindings,
  applyMasterControlPreset,
  comboFromEvent,
  formatCombo,
  isValidCombo,
  keyActions,
  keybindingsLinked,
  resetBindings,
  saveBindings,
  SCORE_GROUP,
  validateBindings,
} from '../state/keybindings.js';

const allGroups = [...new Set(keyActions.map((a) => a.group))];

function downloadJson(name, value) {
  const url = URL.createObjectURL(new Blob([`${JSON.stringify(value, null, 2)}\n`], { type: 'application/json' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

function KeybindingsDialog({ dialogRef, groups }) {
  const capturing = useSignal('');
  const error = useSignal('');
  const notice = useSignal('');
  const fileInput = useRef(null);
  // Escape and the key that finished a capture must not also close the dialog or click the focused button.
  const swallow = useRef('');
  const id = useId();
  const bindings = activeBindings.value;
  const shownGroups = allGroups.filter((g) => groups.includes(g));

  const report = (fn, ok) => {
    error.value = '';
    notice.value = '';
    try {
      const result = fn();
      notice.value = typeof ok === 'function' ? ok(result) : ok;
    } catch (err) {
      error.value = err.message;
    }
  };

  const onKeyDown = (e) => {
    const target = capturing.value;
    if (!target) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.repeat) return;
    if (e.code === 'Escape' && !e.ctrlKey && !e.altKey && !e.shiftKey && !e.metaKey) {
      swallow.current = 'Escape';
      capturing.value = '';
      notice.value = 'Kept the previous shortcut.';
      return;
    }
    const combo = comboFromEvent(e);
    if (!combo) return;
    if (!isValidCombo(combo)) {
      error.value = `${formatCombo(combo)} can’t be a shortcut. Escape and Tab stay reserved.`;
      return;
    }
    const owner = Object.keys(bindings).find((other) => other !== target && bindings[other] === combo);
    if (owner) {
      error.value = `${formatCombo(combo)} is already used by ${actionLabel(owner)}. Clear it there first.`;
      return;
    }
    swallow.current = e.code;
    capturing.value = '';
    report(() => saveBindings({ ...bindings, [target]: combo }), `${actionLabel(target)}: ${formatCombo(combo)}`);
  };

  const onKeyUp = (e) => {
    if (swallow.current && swallow.current === e.code) {
      e.preventDefault();
      swallow.current = '';
    }
  };

  const onCancel = (e) => {
    if (capturing.value || swallow.current === 'Escape') {
      e.preventDefault();
      swallow.current = '';
    }
  };

  const startCapture = (actionId) => {
    error.value = '';
    notice.value = '';
    capturing.value = capturing.value === actionId ? '' : actionId;
  };

  const importFile = async (e) => {
    const input = e.currentTarget;
    const file = input.files?.[0];
    input.value = '';
    if (!file) return;
    error.value = '';
    notice.value = '';
    let parsed;
    try {
      parsed = JSON.parse(await file.text());
    } catch {
      error.value = `${file.name} is not a JSON file.`;
      return;
    }
    const problem = validateBindings(parsed);
    if (problem) {
      error.value = `${file.name}: ${problem}`;
      return;
    }
    report(() => saveBindings(parsed), `Imported ${file.name}.`);
  };

  return (
    <dialog
      ref={bindDialogLightDismiss(dialogRef)}
      class="keybindings-dialog"
      aria-labelledby={`${id}-title`}
      closedby="any"
      onKeyDown={onKeyDown}
      onKeyUp={onKeyUp}
      onCancel={onCancel}
      onClose={() => {
        capturing.value = '';
        error.value = '';
        notice.value = '';
      }}
    >
      <div class="stack">
        <div class="row keybindings-head">
          <h2 id={`${id}-title`}>Keyboard shortcuts</h2>
          <form method="dialog">
            <button class="btn-compact" type="submit">Done</button>
          </form>
        </div>
        <p class="muted">
          Choose an action, then press a key or combo. F13–F24 from Stream Decks and macro pads work too. Escape cancels.{' '}
          {keybindingsLinked.value ? 'Saved to your account and this device.' : 'Saved on this device. Export to move them to another one.'}
        </p>
        {error.value && <p class="error" role="alert">{error.value}</p>}
        {notice.value && <output class="notice">{notice.value}</output>}
        {shownGroups.map((group) => (
          <section key={group} class="stack keybindings-group" aria-labelledby={`${id}-${group}`}>
            <h3 id={`${id}-${group}`}>{group}</h3>
            <ul class="list-reset keybinding-list">
              {keyActions.filter((a) => a.group === group).map((a) => {
                const active = capturing.value === a.id;
                const combo = bindings[a.id];
                return (
                  <li key={a.id} class="keybinding-row">
                    <span class="keybinding-label">{a.label}</span>
                    <button
                      type="button"
                      class="keybinding-combo"
                      aria-pressed={active}
                      aria-label={`${a.label}: ${active ? 'press a key' : formatCombo(combo)}`}
                      onClick={() => startCapture(a.id)}
                    >
                      {active && 'Press keys…'}
                      {!active && (combo ? <kbd>{formatCombo(combo)}</kbd> : <span class="muted">Unbound</span>)}
                    </button>
                    <button
                      type="button"
                      class="btn-compact"
                      aria-label={`Clear ${a.label}`}
                      disabled={!combo}
                      onClick={() => report(() => saveBindings({ ...bindings, [a.id]: '' }), `${a.label} is unbound.`)}
                    >
                      Clear
                    </button>
                  </li>
                );
              })}
            </ul>
          </section>
        ))}
        <div class="row keybindings-actions">
          {shownGroups.includes(SCORE_GROUP) && (
            <button
              type="button"
              class="primary"
              onClick={() => report(applyMasterControlPreset, (cleared) => (cleared.length
                ? `Master Control preset applied. Unbound ${cleared.map(actionLabel).join(', ')}.`
                : 'Master Control preset applied.'))}
            >
              Master Control preset
            </button>
          )}
          <button type="button" onClick={() => report(resetBindings, 'Shortcuts reset to defaults.')}>Reset defaults</button>
          <button type="button" onClick={() => downloadJson('bout-day-shortcuts.json', activeBindings.value)}>Export JSON</button>
          <button type="button" onClick={() => fileInput.current?.click()}>Import JSON</button>
          <input ref={fileInput} type="file" accept=".json,application/json" hidden aria-label="Import shortcuts JSON" onChange={importFile} />
        </div>
      </div>
    </dialog>
  );
}

// ShortcutsButton opens the shared editor; groups only filters what is listed, duplicates are checked across every action.
export function ShortcutsButton({ groups = allGroups, label = 'Shortcuts', class: className = 'btn-compact' }) {
  const dialog = useRef(null);
  return (
    <>
      <button type="button" class={className} aria-haspopup="dialog" onClick={() => dialog.current?.showModal()}>{label}</button>
      <KeybindingsDialog dialogRef={dialog} groups={groups} />
    </>
  );
}
