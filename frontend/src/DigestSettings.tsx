import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api, errorMessage, type Digest } from './api';
import { ErrorToast } from './ErrorToast';

const deviceTimeZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone;

/** The e-mail digest in the profile; shown only when the server can send e-mail. */
export function DigestSettings({ email }: { email: string }) {
  const { t, i18n } = useTranslation();
  const [digest, setDigest] = useState<Digest | null>(null);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  useEffect(() => {
    const controller = new AbortController();
    // Without the settings the profile simply does not offer the digest.
    api.getDigest(controller.signal).then((loaded) => { if (!controller.signal.aborted) setDigest(loaded.frequency === 'off' ? { ...loaded, timeZone: deviceTimeZone() } : loaded); }).catch(() => undefined);
    return () => controller.abort();
  }, []);

  if (!digest?.available) return null;

  // A new choice is meant on this device's clock; until then the stored time zone applies.
  const choose = (change: Partial<Digest>) => setDigest({ ...digest, ...change, timeZone: deviceTimeZone() });
  const hourLabel = (hour: number) => new Intl.DateTimeFormat(i18n.resolvedLanguage, { hour: 'numeric', minute: '2-digit' }).format(new Date(2026, 0, 1, hour));

  async function save(event: FormEvent<HTMLFormElement>, current: Digest) {
    event.preventDefault();
    setError('');
    setNotice('');
    setSaving(true);
    try {
      setDigest(await api.updateDigest({ frequency: current.frequency, hour: current.hour, timeZone: current.timeZone, language: i18n.resolvedLanguage || 'en' }));
      setNotice(t('digest.saved'));
    } catch (reason) {
      setError(errorMessage(reason, t('errors.digest')));
    } finally {
      setSaving(false);
    }
  }

  return (
    <form className="profile-digest" onSubmit={(event) => void save(event, digest)}>
      <p className="profile-form-title">{t('digest.title')}</p>
      <p className="profile-digest-hint">{t('digest.description', { email })}</p>
      <label className="form-label" htmlFor="digest-frequency">{t('digest.frequency')}</label>
      <select className="text-input" id="digest-frequency" value={digest.frequency} onChange={(event) => choose({ frequency: event.target.value as Digest['frequency'] })}>
        {(['off', 'daily', 'weekly'] as const).map((value) => <option key={value} value={value}>{t(`digest.${value}`)}</option>)}
      </select>
      {digest.frequency !== 'off' && <>
        <label className="form-label folder-label" htmlFor="digest-hour">{t('digest.hour', { timeZone: digest.timeZone })}</label>
        <select className="text-input" id="digest-hour" value={digest.hour} onChange={(event) => choose({ hour: Number(event.target.value) })}>
          {Array.from({ length: 24 }, (_, hour) => <option key={hour} value={hour}>{hourLabel(hour)}</option>)}
        </select>
      </>}
      <ErrorToast message={error} onDismiss={() => setError('')} />
      {notice && <p className="profile-success" role="status">{notice}</p>}
      <button className="primary-button modal-submit" type="submit" disabled={saving}>{saving ? t('states.saving') : t('digest.save')}</button>
    </form>
  );
}
