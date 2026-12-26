import { useEffect, useEffectEvent, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { api, errorMessage, isAbortError, type Feed, type Rule, type RuleAction } from './api';
import { Icon } from './AppChrome';
import { ErrorToast } from './ErrorToast';
import { ModalFrame } from './ModalFrame';

const actions: RuleAction[] = ['hide', 'read', 'save'];

/** Lists, adds and deletes the user's rules for new articles. */
export function RulesModal({ feeds, onClose }: { feeds: Feed[]; onClose: () => void }) {
  const { t } = useTranslation();
  const [rules, setRules] = useState<Rule[] | null>(null);
  const [term, setTerm] = useState('');
  const [action, setAction] = useState<RuleAction>('hide');
  const [feedId, setFeedId] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const reportLoadError = useEffectEvent((reason: unknown) => setError(errorMessage(reason, t('errors.rulesLoad'))));
  useEffect(() => {
    const controller = new AbortController();
    api.getRules(controller.signal)
      .then((loaded) => { if (!controller.signal.aborted) setRules(loaded); })
      .catch((reason: unknown) => { if (!controller.signal.aborted && !isAbortError(reason)) reportLoadError(reason); });
    return () => controller.abort();
  }, []);

  async function add(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setBusy(true);
    try {
      const created = await api.createRule({ term: term.trim(), action, feedId: feedId ? Number(feedId) : null });
      setRules((current) => [...(current ?? []), created].sort((a, b) => a.term.localeCompare(b.term)));
      setTerm('');
    } catch (reason) {
      setError(errorMessage(reason, t('errors.ruleSave')));
    } finally {
      setBusy(false);
    }
  }

  async function remove(rule: Rule) {
    setError('');
    try {
      await api.deleteRule(rule.id);
      setRules((current) => current && current.filter((item) => item.id !== rule.id));
    } catch (reason) {
      setError(errorMessage(reason, t('errors.ruleSave')));
    }
  }

  const scope = (rule: Rule) => rule.feedId === null ? t('rules.allFeeds') : feeds.find((feed) => feed.id === rule.feedId)?.title ?? t('rules.oneFeed');

  return (
    <ModalFrame icon="filter" eyebrow={t('reader.library')} title={t('rules.title')} description={t('rules.description')} footnote={t('rules.note')} onClose={onClose}>
      <form className="feed-form" onSubmit={(event) => void add(event)}>
        <div className="form-field">
          <label className="form-label" htmlFor="rule-term">{t('rules.term')}</label>
          <input className="text-input" id="rule-term" autoFocus required maxLength={160} value={term} onChange={(event) => setTerm(event.target.value)} />
        </div>
        <div className="rule-options">
          <div className="form-field">
            <label className="form-label" htmlFor="rule-action">{t('rules.action')}</label>
            <select className="text-input" id="rule-action" value={action} onChange={(event) => setAction(event.target.value as RuleAction)}>
              {actions.map((value) => <option key={value} value={value}>{t(`rules.action.${value}`)}</option>)}
            </select>
          </div>
          <div className="form-field">
            <label className="form-label" htmlFor="rule-feed">{t('rules.feed')}</label>
            <select className="text-input" id="rule-feed" value={feedId} onChange={(event) => setFeedId(event.target.value)}>
              <option value="">{t('rules.allFeeds')}</option>
              {feeds.map((feed) => <option key={feed.id} value={feed.id}>{feed.title}</option>)}
            </select>
          </div>
        </div>
        <ErrorToast message={error} onDismiss={() => setError('')} />
        <button className="primary-button modal-submit" type="submit" disabled={busy}>{t('rules.add')}</button>
      </form>
      <div className="folder-management-list rule-list">
        {rules === null ? <p className="folder-management-empty">{t('states.loading')}</p> : rules.length === 0 ? <p className="folder-management-empty">{t('rules.empty')}</p> : rules.map((rule) => <div className="folder-management-row" key={rule.id}>
          <div className="folder-management-copy"><strong>{rule.term}</strong><span>{t(`rules.action.${rule.action}`)} · {scope(rule)}</span></div>
          <button className="folder-management-action folder-management-delete" type="button" aria-label={t('rules.deleteFor', { term: rule.term })} title={t('rules.delete')} onClick={() => void remove(rule)}><Icon name="trash" size={16} /></button>
        </div>)}
      </div>
    </ModalFrame>
  );
}
