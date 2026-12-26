import { useEffect, useEffectEvent, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api, errorMessage, isAbortError, type AppPassword } from './api';
import { Icon } from './AppChrome';
import { ErrorToast } from './ErrorToast';
import { ModalFrame } from './ModalFrame';

/** Connects feed reader apps: the server address and one revocable password per app. */
export function AppPasswordsModal({ email, onClose }: { email: string; onClose: () => void }) {
  const { t, i18n } = useTranslation();
  const [passwords, setPasswords] = useState<AppPassword[] | null>(null);
  const [created, setCreated] = useState<{ id: number; password: string } | null>(null);
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const reportLoadError = useEffectEvent((reason: unknown) => setError(errorMessage(reason, t('errors.appPasswords'))));
  useEffect(() => {
    const controller = new AbortController();
    api.getAppPasswords(controller.signal)
      .then((loaded) => { if (!controller.signal.aborted) setPasswords(loaded); })
      .catch((reason: unknown) => { if (!controller.signal.aborted && !isAbortError(reason)) reportLoadError(reason); });
    return () => controller.abort();
  }, []);

  async function create(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setBusy(true);
    try {
      const { password, ...entry } = await api.createAppPassword(name.trim());
      setCreated({ id: entry.id, password });
      setPasswords((current) => [entry, ...(current ?? [])]);
      setName('');
    } catch (reason) {
      setError(errorMessage(reason, t('errors.appPasswords')));
    } finally {
      setBusy(false);
    }
  }

  async function remove(entry: AppPassword) {
    setError('');
    try {
      await api.deleteAppPassword(entry.id);
      setPasswords((current) => current && current.filter((item) => item.id !== entry.id));
      setCreated((current) => current?.id === entry.id ? null : current);
    } catch (reason) {
      setError(errorMessage(reason, t('errors.appPasswords')));
    }
  }

  const date = (value: string) => new Intl.DateTimeFormat(i18n.resolvedLanguage, { dateStyle: 'medium' }).format(new Date(value));

  return (
    <ModalFrame icon="phone" eyebrow={t('reader.library')} title={t('appPasswords.title')} description={t('appPasswords.description')} footnote={t('appPasswords.note')} onClose={onClose}>
      <dl className="app-connection">
        <div><dt>{t('appPasswords.server')}</dt><dd>{window.location.origin}/api/greader</dd></div>
        <div><dt>{t('appPasswords.user')}</dt><dd>{email}</dd></div>
        <div><dt>{t('appPasswords.password')}</dt><dd>{created ? <strong>{created.password}</strong> : t('appPasswords.createFirst')}</dd></div>
      </dl>
      {created && <p className="app-password-once" role="status">{t('appPasswords.once')}</p>}
      <form className="feed-form" onSubmit={(event) => void create(event)}>
        <div className="form-field">
          <label className="form-label" htmlFor="app-password-name">{t('appPasswords.name')}</label>
          <input className="text-input" id="app-password-name" autoFocus required maxLength={60} placeholder={t('appPasswords.namePlaceholder')} value={name} onChange={(event) => setName(event.target.value)} />
        </div>
        <ErrorToast message={error} onDismiss={() => setError('')} />
        <button className="primary-button modal-submit" type="submit" disabled={busy}>{t('appPasswords.create')}</button>
      </form>
      <div className="folder-management-list rule-list">
        {passwords === null ? <p className="folder-management-empty">{t('states.loading')}</p> : passwords.map((entry) => <div className="folder-management-row" key={entry.id}>
          <div className="folder-management-copy"><strong>{entry.name}</strong><span>{entry.lastUsedAt ? t('appPasswords.lastUsed', { date: date(entry.lastUsedAt) }) : t('appPasswords.neverUsed')}</span></div>
          <button className="folder-management-action folder-management-delete" type="button" aria-label={t('appPasswords.deleteFor', { name: entry.name })} title={t('appPasswords.delete')} onClick={() => void remove(entry)}><Icon name="trash" size={16} /></button>
        </div>)}
      </div>
    </ModalFrame>
  );
}
