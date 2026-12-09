import { useEffect } from 'preact/hooks';
import { useSignal } from '@preact/signals';
import { api, get, put } from '../state/api.js';

const templatePath = '/api/auth/statsbook-template';
const wftdaStatsbook = 'https://resources.wftda.org/competition/statsbook/';

function workbookBase64(file) {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result.slice(reader.result.indexOf(',') + 1));
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(file);
  });
}

export function StatsbookTemplateSettings() {
  const settings = useSignal(null);
  const busy = useSignal(false);
  const error = useSignal('');
  const notice = useSignal('');

  useEffect(() => {
    let active = true;
    get(templatePath)
      .then((result) => {
        if (active) settings.value = result;
      })
      .catch((err) => {
        if (active) error.value = err.message;
      });
    return () => { active = false; };
  }, []);

  const upload = async (e) => {
    e.preventDefault();
    const form = e.currentTarget;
    const file = form.elements.workbook.files[0];
    error.value = '';
    notice.value = '';
    if (!file || file.size > settings.value.max_bytes) {
      error.value = 'Choose a blank StatsBook workbook no larger than 1 MiB.';
      return;
    }
    busy.value = true;
    try {
      await put(templatePath, { workbook: await workbookBase64(file) });
      settings.value = { ...settings.value, configured: true };
      notice.value = 'Blank StatsBook saved.';
      form.reset();
    } catch (err) {
      error.value = err.message;
    } finally {
      busy.value = false;
    }
  };

  const remove = async () => {
    busy.value = true;
    error.value = '';
    notice.value = '';
    try {
      await api(templatePath, { method: 'DELETE' });
      settings.value = { ...settings.value, configured: false };
      notice.value = 'Saved StatsBook removed.';
    } catch (err) {
      error.value = err.message;
    } finally {
      busy.value = false;
    }
  };

  return (
    <section id="statsbook-template" class="card stack" aria-labelledby="statsbook-template-heading">
      <h2 id="statsbook-template-heading">StatsBook template</h2>
      <p><a href={wftdaStatsbook}>Download a blank StatsBook from WFTDA</a> and save it here once for your bout exports.</p>
      {error.value && <p class="error" role="alert">{error.value}</p>}
      {notice.value && <output class="notice">{notice.value}</output>}
      {settings.value && (
        <form class="stack" onSubmit={upload}>
          <label htmlFor="statsbook-workbook">Blank workbook (.xlsx, up to 1 MiB)</label>
          <input id="statsbook-workbook" name="workbook" type="file" accept=".xlsx" required disabled={busy.value} />
          <div class="row">
            <button class="primary" type="submit" disabled={busy.value}>
              {settings.value.configured ? 'Replace template' : 'Upload template'}
            </button>
            {settings.value.configured && (
              <button type="button" onClick={remove} disabled={busy.value}>Remove saved template</button>
            )}
          </div>
        </form>
      )}
    </section>
  );
}
