import { useTranslation } from 'react-i18next';
import './i18n';
import { useEffect, useEffectEvent, useState, type FormEvent } from 'react';
import { api, errorMessage, isAbortError, stripMarkup, type AdminSettings, type BlockedFeedArticle, type FeedPreview, type FeedRequest, type SessionUser, type StopWord, type UserRole } from './api';
import { ErrorToast } from './ErrorToast';

const intervalChoices = [5, 10, 15, 30, 60, 120, 360, 720, 1440];
type AdminSection = 'settings' | 'feedRequests' | 'filter' | 'blocked' | 'users';
type AccountAction = { userID: number; action: 'disable' | 'signOut' | 'password' };

type AdminPanelProps = {
  /** The signed-in administrator; their own row cannot be disabled or change role. */
  currentUserId?: number;
  /** Called after the administrator signed themselves out everywhere. */
  onSignedOut?: () => void;
};

function requestersOf(request: FeedRequest): string[] {
  return request.requesters?.length ? request.requesters : [request.requestedBy];
}

function intervalOptions(current: number | null) {
  return [...new Set([...intervalChoices, ...(current === null ? [] : [current])])].sort((a, b) => a - b);
}

export function AdminPanel({ currentUserId, onSignedOut }: AdminPanelProps = {}) {
  const { t, i18n } = useTranslation();
  const [settings, setSettings] = useState<AdminSettings | null>(null);
  const [activeSection, setActiveSection] = useState<AdminSection>('settings');
  const [feedRequests, setFeedRequests] = useState<FeedRequest[]>([]);
  const [feedRequestTotal, setFeedRequestTotal] = useState(0);
  const [feedRequestCursor, setFeedRequestCursor] = useState<string | null>(null);
  const [loadingMoreRequests, setLoadingMoreRequests] = useState(false);
  const [stopWords, setStopWords] = useState<StopWord[]>([]);
  const [blockedArticles, setBlockedArticles] = useState<BlockedFeedArticle[]>([]);
  const [blockedCursor, setBlockedCursor] = useState<string | null>(null);
  const [loadingMoreBlocked, setLoadingMoreBlocked] = useState(false);
  const [previews, setPreviews] = useState<Record<number, FeedPreview>>({});
  const [previewingID, setPreviewingID] = useState<number | null>(null);
  const [refreshInterval, setRefreshInterval] = useState('15');
  const [sharedTTL, setSharedTTL] = useState('15');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<UserRole>('Reader');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [stopWordInput, setStopWordInput] = useState('');
  const [moderatingIDs, setModeratingIDs] = useState<number[]>([]);
  const [confirmingAccount, setConfirmingAccount] = useState<AccountAction | null>(null);
  const [newPassword, setNewPassword] = useState('');
  const [accountBusyID, setAccountBusyID] = useState<number | null>(null);

  const sections: { id: AdminSection; label: string; icon: string; count?: number }[] = [
    { id: 'settings', label: t('admin.sectionSettings'), icon: '◷' },
    { id: 'feedRequests', label: t('admin.sectionFeedRequests'), icon: '⌁', count: feedRequestTotal },
    { id: 'filter', label: t('admin.sectionFilter'), icon: '⊘', count: stopWords.length },
    { id: 'blocked', label: t('admin.sectionBlocked'), icon: '≡', count: blockedArticles.length },
    { id: 'users', label: t('admin.sectionUsers'), icon: '◎', count: settings?.users.length || 0 },
  ];

  async function loadSettings() {
    const [next, requests, words, blocked] = await Promise.all([
      api.getAdminSettings(), api.getFeedRequests(), api.getStopWords(), api.getBlockedFeedArticles(),
    ]);
    setSettings(next);
    setFeedRequests(requests.requests);
    setFeedRequestTotal(requests.total);
    setFeedRequestCursor(requests.nextCursor);
    setStopWords(words);
    setBlockedArticles(blocked.articles);
    setBlockedCursor(blocked.nextCursor);
    setRefreshInterval(String(next.refreshIntervalMinutes));
    setSharedTTL(String(next.sharedFeedTTLMinutes));
  }

  const reportLoadError = useEffectEvent((reason: unknown) => setError(errorMessage(reason, t('errors.adminLoad'))));

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    Promise.all([api.getAdminSettings(signal), api.getFeedRequests(signal), api.getStopWords(signal), api.getBlockedFeedArticles(signal)])
      .then(([next, requests, words, blocked]) => {
        if (signal.aborted) return;
        setSettings(next);
        setFeedRequests(requests.requests);
        setFeedRequestTotal(requests.total);
        setFeedRequestCursor(requests.nextCursor);
        setStopWords(words);
        setBlockedArticles(blocked.articles);
        setBlockedCursor(blocked.nextCursor);
        setRefreshInterval(String(next.refreshIntervalMinutes));
        setSharedTTL(String(next.sharedFeedTTLMinutes));
        setLoading(false);
      })
      .catch((reason: unknown) => {
        if (signal.aborted || isAbortError(reason)) return;
        reportLoadError(reason);
        setLoading(false);
      });
    return () => controller.abort();
  }, []);

  async function addStopWord(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setNotice('');
    try {
      const word = await api.addStopWord(stopWordInput);
      setStopWords((current) => [...current, word].sort((a, b) => a.term.localeCompare(b.term)));
      setStopWordInput('');
      setNotice(t('admin.stopWordAdded'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.stopWordSave'));
    }
  }

  async function removeStopWord(word: StopWord) {
    setError('');
    setNotice('');
    try {
      await api.deleteStopWord(word.id);
      setStopWords((current) => current.filter((item) => item.id !== word.id));
      setNotice(t('admin.stopWordRemoved'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.stopWordSave'));
    }
  }

  async function createAccount(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setNotice('');
    setSaving(true);
    try {
      await api.createUser({ email: email.trim(), password, role });
      setEmail('');
      setPassword('');
      await loadSettings();
      setNotice(t('admin.created'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.userCreate'));
    } finally {
      setSaving(false);
    }
  }

  async function loadMoreFeedRequests() {
    if (feedRequestCursor === null) return;
    setError('');
    setLoadingMoreRequests(true);
    try {
      // The cursor marks the last loaded request, so requests decided meanwhile
      // (here or by another administrator) do not shift the next page.
      const page = await api.getFeedRequests(undefined, feedRequestCursor);
      setFeedRequests((current) => {
        const known = new Set(current.map((item) => item.id));
        return [...current, ...page.requests.filter((item) => !known.has(item.id))];
      });
      setFeedRequestTotal(page.total);
      setFeedRequestCursor(page.nextCursor);
    } catch (reason) {
      setError(errorMessage(reason, t('errors.feedRequestsLoad')));
    } finally {
      setLoadingMoreRequests(false);
    }
  }

  async function loadMoreBlocked() {
    if (blockedCursor === null) return;
    setError('');
    setLoadingMoreBlocked(true);
    try {
      const page = await api.getBlockedFeedArticles(undefined, blockedCursor);
      setBlockedArticles((current) => {
        const known = new Set(current.map((item) => item.id));
        return [...current, ...page.articles.filter((item) => !known.has(item.id))];
      });
      setBlockedCursor(page.nextCursor);
    } catch (reason) {
      setError(errorMessage(reason, t('errors.blockedArticlesLoad')));
    } finally {
      setLoadingMoreBlocked(false);
    }
  }

  async function previewFeedRequest(request: FeedRequest) {
    setError('');
    setPreviewingID(request.id);
    try {
      const preview = await api.previewFeedRequest(request.id);
      setPreviews((current) => ({ ...current, [request.id]: preview }));
    } catch (reason) {
      setError(errorMessage(reason, t('errors.feedPreview')));
    } finally {
      setPreviewingID(null);
    }
  }

  function previewDetails(request: FeedRequest) {
    const preview = previews[request.id];
    if (!preview) return null;
    // A feed that moved elsewhere is approved at its new address.
    const moved = preview.isFeed && preview.url !== request.url;
    return <div className="admin-feed-preview" role="status">
      {preview.problem ? <p>{t('admin.previewProblem', { problem: preview.problem })}</p> : <>
        <p>{t(preview.isFeed ? 'admin.previewFeed' : preview.candidates.length > 0 ? 'admin.previewPage' : 'admin.previewNoFeed', { title: preview.title || preview.url })}</p>
        {preview.articles.length > 0 && <ul>{preview.articles.map((title, index) => <li key={index}>{stripMarkup(title)}</li>)}</ul>}
        {(moved ? [{ url: preview.url, title: '' }] : preview.candidates).map((candidate) => <div className="admin-feed-candidate" key={candidate.url}>
          <span>{candidate.title && <strong>{candidate.title}</strong>}<code>{candidate.url}</code></span>
          <button className="secondary-button" type="button" aria-label={t('admin.approveCandidateFor', { url: candidate.url })} onClick={() => void decideFeedRequest(request, true, candidate.url)}>{t('admin.approveCandidate')}</button>
        </div>)}
      </>}
    </div>;
  }

  async function decideFeedRequest(request: FeedRequest, approve: boolean, feedUrl?: string) {
    setError('');
    setNotice('');
    try {
      if (approve) await (feedUrl ? api.approveFeedRequest(request.id, feedUrl) : api.approveFeedRequest(request.id));
      else await api.rejectFeedRequest(request.id);
      setFeedRequests((current) => current.filter((item) => item.id !== request.id));
      setFeedRequestTotal((current) => Math.max(0, current - 1));
      setNotice(approve ? t('admin.feedApproved') : t('admin.feedRejected'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.feedRequest'));
    }
  }

  async function decideBlockedArticle(item: BlockedFeedArticle, allow: boolean) {
    setError('');
    setNotice('');
    setModeratingIDs((current) => [...current, item.id]);
    try {
      if (allow) await api.allowBlockedFeedArticle(item.id);
      else await api.rejectBlockedFeedArticle(item.id);
      setBlockedArticles((current) => current.map((article) => article.id === item.id
        ? { ...article, status: allow ? 'allowed' : 'rejected', canModerate: !allow }
        : article));
      setNotice(t(allow ? 'admin.articleAllowed' : 'admin.articleRejected'));
      try {
        const fresh = await api.getBlockedFeedArticles();
        // Without further loaded pages the first page is the whole view.
        if (blockedArticles.length <= 100) {
          setBlockedArticles(fresh.articles);
          setBlockedCursor(fresh.nextCursor);
        }
      } catch {
        setError(t('errors.articleQueueRefresh'));
      }
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.articleModeration'));
    } finally {
      setModeratingIDs((current) => current.filter((id) => id !== item.id));
    }
  }

  async function saveSettings(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setNotice('');
    const refreshIntervalMinutes = Number(refreshInterval);
    const sharedFeedTTLMinutes = Number(sharedTTL);
    if (![refreshIntervalMinutes, sharedFeedTTLMinutes].every((value) => Number.isInteger(value) && value >= 5 && value <= 1440)) {
      setError(t('admin.invalidIntervals'));
      return;
    }
    setSaving(true);
    try {
      await api.updateAdminSettings({ refreshIntervalMinutes, sharedFeedTTLMinutes });
      await loadSettings();
      setNotice(t('admin.settingsSaved'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.settingsSave'));
    } finally {
      setSaving(false);
    }
  }

  async function updateRole(userID: number, nextRole: UserRole) {
    if (!settings) return;
    setError('');
    setNotice('');
    try {
      const updated = await api.updateUser(userID, { role: nextRole });
      setSettings({ ...settings, users: settings.users.map((user) => user.id === userID ? updated : user) });
      setNotice(t('admin.roleUpdated'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.roleUpdate'));
      await loadSettings().catch(() => undefined);
    }
  }

  async function updateUserInterval(userID: number, value: string) {
    if (!settings) return;
    setError('');
    setNotice('');
    const refreshIntervalMinutes = value === '' ? null : Number(value);
    try {
      const updated = await api.updateUser(userID, { refreshIntervalMinutes });
      setSettings({ ...settings, users: settings.users.map((user) => user.id === userID ? updated : user) });
      setNotice(refreshIntervalMinutes === null ? t('admin.inheritedInterval') : t('admin.userIntervalSaved'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.userIntervalSave'));
      await loadSettings().catch(() => undefined);
    }
  }

  async function setAccountDisabled(user: SessionUser, disabled: boolean) {
    if (!settings) return;
    setError('');
    setNotice('');
    setConfirmingAccount(null);
    setAccountBusyID(user.id);
    try {
      const updated = await api.updateUser(user.id, { disabled });
      setSettings((current) => current && { ...current, users: current.users.map((item) => item.id === user.id ? updated : item) });
      setNotice(t(disabled ? 'admin.accountDisabledNotice' : 'admin.accountEnabledNotice'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.accountStatus'));
      await loadSettings().catch(() => undefined);
    } finally {
      setAccountBusyID(null);
    }
  }

  async function signOutEverywhere(user: SessionUser) {
    setError('');
    setNotice('');
    setConfirmingAccount(null);
    setAccountBusyID(user.id);
    try {
      await api.signOutUser(user.id);
      if (user.id === currentUserId) {
        onSignedOut?.();
        return;
      }
      setNotice(t('admin.signedOutNotice'));
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : t('errors.userSignOut'));
    } finally {
      setAccountBusyID(null);
    }
  }

  async function resetPassword(event: FormEvent<HTMLFormElement>, user: SessionUser) {
    event.preventDefault();
    setError('');
    setNotice('');
    setAccountBusyID(user.id);
    try {
      await api.resetUserPassword(user.id, newPassword);
      setNewPassword('');
      setConfirmingAccount(null);
      setNotice(t('admin.passwordResetNotice', { email: user.email }));
    } catch (reason) {
      setError(errorMessage(reason, t('errors.passwordReset')));
    } finally {
      setAccountBusyID(null);
    }
  }

  function passwordForm() {
    const user = confirmingAccount?.action === 'password' ? settings?.users.find((item) => item.id === confirmingAccount.userID) : undefined;
    if (!user) return null;
    return <form className="admin-account-confirm admin-password-form" onSubmit={(event) => void resetPassword(event, user)}>
      <label className="admin-field-label" htmlFor="reset-password">{t('admin.newPasswordFor', { email: user.email })}</label>
      <input className="admin-text-input" id="reset-password" key={user.id} type="password" autoComplete="new-password" autoFocus minLength={12} required value={newPassword} onChange={(event) => setNewPassword(event.target.value)} placeholder={t('profile.passwordHint')} />
      <p>{t('admin.resetPasswordNote')}</p>
      <div className="admin-request-actions">
        <button className="primary-button" type="submit" disabled={accountBusyID === user.id}>{t('admin.setPassword')}</button>
        <button className="secondary-button" type="button" onClick={() => setConfirmingAccount(null)}>{t('admin.cancelAction')}</button>
      </div>
    </form>;
  }

  function accountActions(user: SessionUser) {
    const isSelf = user.id === currentUserId;
    const busy = accountBusyID === user.id;
    if (confirmingAccount?.userID === user.id && confirmingAccount.action !== 'password') {
      const disabling = confirmingAccount.action === 'disable';
      const prompt = disabling ? t('admin.confirmDisable', { email: user.email }) : t(isSelf ? 'admin.confirmSignOutSelf' : 'admin.confirmSignOut', { email: user.email });
      return <div className="admin-account-confirm" role="group" aria-label={prompt}>
        <p>{prompt}</p>
        <div className="admin-request-actions">
          <button className="primary-button" type="button" disabled={busy} onClick={() => void (disabling ? setAccountDisabled(user, true) : signOutEverywhere(user))}>{t('admin.confirmAction')}</button>
          <button className="secondary-button" type="button" onClick={() => setConfirmingAccount(null)}>{t('admin.cancelAction')}</button>
        </div>
      </div>;
    }
    return <div className="admin-account-actions">
      {!isSelf && (user.disabled
        ? <button className="secondary-button" type="button" disabled={busy} aria-label={t('admin.enableAccountFor', { email: user.email })} onClick={() => void setAccountDisabled(user, false)}>{t('admin.enableAccount')}</button>
        : <button className="secondary-button admin-danger-button" type="button" disabled={busy} aria-label={t('admin.disableAccountFor', { email: user.email })} onClick={() => setConfirmingAccount({ userID: user.id, action: 'disable' })}>{t('admin.disableAccount')}</button>)}
      {!isSelf && <button className="secondary-button" type="button" disabled={busy} aria-label={t('admin.resetPasswordFor', { email: user.email })} onClick={() => { setNewPassword(''); setConfirmingAccount({ userID: user.id, action: 'password' }); }}>{t('admin.resetPassword')}</button>}
      {!user.disabled && <button className="secondary-button" type="button" disabled={busy} aria-label={t('admin.signOutEverywhereFor', { email: user.email })} onClick={() => setConfirmingAccount({ userID: user.id, action: 'signOut' })}>{t('admin.signOutEverywhere')}</button>}
    </div>;
  }

  return (
    <section className="admin-panel" aria-labelledby="admin-title">
      <header className="admin-heading">
        <div>
          <p className="admin-eyebrow"><span />{t('admin.eyebrow')}</p>
          <h1 id="admin-title">{t('admin.title')}</h1>
          <p>{t('admin.description')}</p>
        </div>
        <span className="admin-shield" aria-hidden="true">✳</span>
      </header>

      <ErrorToast message={error} onDismiss={() => setError('')} />
      {notice && <div className="admin-notice" role="status">{notice}</div>}
      {loading ? <div className="admin-loading">{t('states.loadingSettings')}</div> : <>
        <div className="admin-workspace">
          <nav className="admin-subnav" aria-label={t('admin.sections')}>
            <p className="admin-subnav-title">{t('admin.sections')}</p>
            {sections.map((section) => <button
              key={section.id}
              className={`admin-subnav-item${activeSection === section.id ? ' active' : ''}`}
              type="button"
              aria-current={activeSection === section.id ? 'page' : undefined}
              onClick={() => setActiveSection(section.id)}
            >
              <span className="admin-subnav-icon" aria-hidden="true">{section.icon}</span>
              <span className="admin-subnav-label">{section.label}</span>
              {section.count !== undefined && <span className="admin-subnav-count" aria-hidden="true">{section.count}</span>}
            </button>)}
          </nav>

          <div className="admin-section-content">
            {activeSection === 'settings' && <form className="admin-card" onSubmit={(event) => void saveSettings(event)}>
              <div className="admin-card-heading"><span className="admin-card-icon">◷</span><div><h2>{t('admin.refreshTitle')}</h2><p>{t('admin.refreshDescription')}</p></div></div>
              <div className="admin-interval-grid">
                <div className="admin-setting-block">
                  <div className="admin-setting-heading">
                    <label className="admin-field-label" htmlFor="scheduler-interval">{t('admin.schedulerInterval')}</label>
                    <span className="admin-setting-status active">{t('admin.active')}</span>
                  </div>
                  <div className="admin-number-wrap"><input id="scheduler-interval" type="number" min="5" max="1440" step="1" value={refreshInterval} onChange={(event) => setRefreshInterval(event.target.value)} /><span>{t('common.minutesShort')}</span></div>
                  <p className="admin-field-note">{t('admin.defaultForUsers')}</p>
                </div>
                <div className="admin-setting-block">
                  <div className="admin-setting-heading">
                    <label className="admin-field-label" htmlFor="shared-ttl">{t('admin.sharedTTL')}</label>
                    <span className="admin-setting-status active">{t('admin.active')}</span>
                  </div>
                  <div className="admin-number-wrap"><input id="shared-ttl" type="number" min="5" max="1440" step="1" value={sharedTTL} onChange={(event) => setSharedTTL(event.target.value)} /><span>{t('common.minutesShort')}</span></div>
                  <p className="admin-field-note">{t('admin.ttlDescription')}</p>
                </div>
              </div>
              <button className="primary-button admin-save" type="submit" disabled={saving}>{saving ? t('states.saving') : t('admin.saveIntervals')}</button>
            </form>}

            {activeSection === 'feedRequests' && <section className="admin-card" aria-labelledby="feed-requests-title">
              <div className="admin-card-heading"><span className="admin-card-icon users-icon">⌁</span><div><h2 id="feed-requests-title">{t('admin.feedRequests')}</h2><p>{t('admin.feedRequestsDescription')}</p></div><span className="admin-user-count">{feedRequestTotal}</span></div>
              {feedRequests.length === 0 ? (feedRequestCursor === null && <p className="admin-schedule-notice">{t('admin.noFeedRequests')}</p>) : <div className="admin-table-wrap"><table className="admin-table admin-requests-table"><thead><tr><th scope="col">{t('admin.feedRequestUrl')}</th><th scope="col">{t('admin.feedRequestUser')}</th><th scope="col">{t('admin.feedRequestFolder')}</th><th scope="col">{t('admin.feedRequestActions')}</th></tr></thead><tbody>
                {feedRequests.map((request) => <tr key={request.id}>
                  <td><a href={request.url} target="_blank" rel="noreferrer">{request.url}</a>{previewDetails(request)}</td>
                  <td><ul className="admin-requesters">{requestersOf(request).map((requester) => <li key={requester}>{requester}</li>)}</ul></td>
                  <td>{request.folderName || t('folder.none')}</td>
                  <td><div className="admin-request-actions"><button className="secondary-button" type="button" disabled={previewingID !== null} aria-label={t('admin.previewRequestFor', { url: request.url })} onClick={() => void previewFeedRequest(request)}>{previewingID === request.id ? t('states.loading') : t('admin.previewRequest')}</button><button className="primary-button" type="button" onClick={() => void decideFeedRequest(request, true)}>{t('admin.approveFeed')}</button><button className="secondary-button" type="button" onClick={() => void decideFeedRequest(request, false)}>{t('admin.rejectFeed')}</button></div></td>
                </tr>)}
              </tbody></table></div>}
              {feedRequestCursor !== null && <div className="admin-requests-more">
                <p>{t('admin.feedRequestsShown', { shown: feedRequests.length, total: feedRequestTotal })}</p>
                <button className="secondary-button" type="button" disabled={loadingMoreRequests} onClick={() => void loadMoreFeedRequests()}>{loadingMoreRequests ? t('states.loading') : t('actions.loadMore')}</button>
              </div>}
            </section>}

            {activeSection === 'filter' && <section className="admin-card" aria-labelledby="stop-words-title">
              <div className="admin-card-heading"><span className="admin-card-icon">⊘</span><div><h2 id="stop-words-title">{t('admin.stopWords')}</h2><p>{t('admin.stopWordsDescription')}</p></div><span className="admin-user-count">{stopWords.length}</span></div>
              <form className="admin-stop-word-form" onSubmit={(event) => void addStopWord(event)}>
                <label className="visually-hidden" htmlFor="new-stop-word">{t('admin.stopWordInput')}</label>
                <input className="admin-text-input" id="new-stop-word" maxLength={160} required value={stopWordInput} onChange={(event) => setStopWordInput(event.target.value)} placeholder={t('admin.stopWordPlaceholder')} />
                <button className="primary-button" type="submit">{t('admin.addStopWord')}</button>
              </form>
              {stopWords.length === 0 ? <p className="admin-schedule-notice">{t('admin.noStopWords')}</p> : <div className="admin-table-wrap"><table className="admin-table"><thead><tr><th scope="col">{t('admin.stopWordTerm')}</th><th scope="col">{t('admin.stopWordActions')}</th></tr></thead><tbody>
                {stopWords.map((word) => <tr key={word.id}><td>{word.term}</td><td><button className="secondary-button" type="button" onClick={() => void removeStopWord(word)}>{t('admin.removeStopWord')}</button></td></tr>)}
              </tbody></table></div>}
            </section>}

            {activeSection === 'blocked' && <section className="admin-card" aria-labelledby="blocked-articles-title">
              <div className="admin-card-heading"><span className="admin-card-icon users-icon">≡</span><div><h2 id="blocked-articles-title">{t('admin.blockedArticles')}</h2><p>{t('admin.blockedArticlesDescription')}</p></div><span className="admin-user-count">{blockedArticles.length}</span></div>
              {blockedArticles.length === 0 ? <p className="admin-schedule-notice">{t('admin.noBlockedArticles')}</p> : <div className="admin-table-wrap"><table className="admin-table admin-quarantine-table"><thead><tr><th scope="col">{t('admin.blockedArticle')}</th><th scope="col">{t('admin.blockedFeed')}</th><th scope="col">{t('admin.feedAddedBy')}</th><th scope="col">{t('admin.matchedTerm')}</th><th scope="col">{t('admin.publishedAt')}</th><th scope="col">{t('admin.blockedAt')}</th><th scope="col">{t('admin.articleStatus')}</th><th scope="col">{t('admin.articleActions')}</th></tr></thead><tbody>
                {blockedArticles.map((item) => <tr key={item.id}>
                  <td>{item.articleUrl ? <a href={item.articleUrl} target="_blank" rel="noreferrer">{item.articleTitle}</a> : item.articleTitle}{item.summary && <p className="admin-field-note">{stripMarkup(item.summary)}</p>}</td>
                  <td><a href={item.feedUrl} target="_blank" rel="noreferrer">{item.feedTitle}</a></td>
                  <td>{item.addedBy || t('admin.unknownFeedOwner')}</td>
                  <td><code>{item.matchedTerm}</code></td>
                  <td>{item.publishedAt ? <time dateTime={item.publishedAt}>{new Date(item.publishedAt).toLocaleString(i18n.resolvedLanguage)}</time> : t('admin.publicationUnknown')}</td>
                  <td><time dateTime={item.lastBlockedAt}>{new Date(item.lastBlockedAt).toLocaleString(i18n.resolvedLanguage)}</time></td>
                  <td>{t(`admin.articleStatus.${item.status || 'pending'}`)}</td>
                  <td>{item.canModerate && (item.status === 'pending' || item.status === 'rejected') ? <div className="admin-request-actions">
                    <button className="primary-button" type="button" disabled={moderatingIDs.includes(item.id)} onClick={() => void decideBlockedArticle(item, true)}>{t('admin.allowArticle')}</button>
                    <button className="secondary-button" type="button" disabled={moderatingIDs.includes(item.id)} onClick={() => void decideBlockedArticle(item, false)}>{t('admin.rejectArticle')}</button>
                  </div> : <span className="admin-field-note">{t(item.status === 'allowed' ? 'admin.articleAlreadyAllowed' : 'admin.legacyBlockedArticle')}</span>}</td>
                </tr>)}
              </tbody></table></div>}
              {blockedCursor !== null && <div className="admin-requests-more">
                <p>{t('admin.blockedArticlesShown', { count: blockedArticles.length })}</p>
                <button className="secondary-button" type="button" disabled={loadingMoreBlocked} onClick={() => void loadMoreBlocked()}>{loadingMoreBlocked ? t('states.loading') : t('actions.loadMore')}</button>
              </div>}
            </section>}

            {activeSection === 'users' && <div className="admin-user-management">
              <form className="admin-card" onSubmit={(event) => void createAccount(event)}>
                <div className="admin-card-heading"><span className="admin-card-icon account-icon">＋</span><div><h2>{t('admin.newUser')}</h2><p>{t('admin.newUserDescription')}</p></div></div>
                <label className="admin-field-label" htmlFor="new-user-email">{t('admin.newUserEmail')}</label>
                <input className="admin-text-input" id="new-user-email" type="email" autoComplete="off" required value={email} onChange={(event) => setEmail(event.target.value)} placeholder="reader@example.com" />
                <label className="admin-field-label admin-field-spaced" htmlFor="new-user-password">{t('admin.initialPassword')}</label>
                <input className="admin-text-input" id="new-user-password" type="password" autoComplete="new-password" minLength={12} required value={password} onChange={(event) => setPassword(event.target.value)} placeholder={t('profile.passwordHint')} />
                <label className="admin-field-label admin-field-spaced" htmlFor="new-user-role">{t('admin.newUserRole')}</label>
                <select className="admin-select" id="new-user-role" value={role} onChange={(event) => setRole(event.target.value as UserRole)}><option value="Reader">{t('roles.reader')}</option><option value="Administrator">{t('roles.administrator')}</option></select>
                <p className="admin-field-note">{t('admin.passwordNotice')}</p>
                <button className="primary-button admin-save" type="submit" disabled={saving}>{saving ? t('states.creating') : t('admin.createUser')}</button>
              </form>

              <section className="admin-card" aria-labelledby="users-title">
                <div className="admin-card-heading"><span className="admin-card-icon users-icon">◎</span><div><h2 id="users-title">{t('admin.users')}</h2><p>{t('admin.usersDescription')}</p></div><span className="admin-user-count" aria-label={t('admin.userCount', { count: settings?.users.length || 0 })}>{settings?.users.length || 0}</span></div>
                <div className="admin-table-wrap"><table className="admin-table"><thead><tr><th scope="col">{t('admin.userColumn')}</th><th scope="col">{t('admin.roleColumn')}</th><th scope="col">{t('admin.intervalColumn')}</th><th scope="col">{t('admin.accountActionsColumn')}</th></tr></thead><tbody>
                  {settings?.users.map((user) => <tr key={user.id} className={user.disabled ? 'admin-user-disabled' : undefined}>
                    <td><span className="admin-user-avatar">{user.email.slice(0, 1).toUpperCase()}</span><span className="admin-user-identity"><span className="admin-user-email">{user.email}</span><span className="admin-user-badges">
                      <span className={`admin-account-status ${user.disabled ? 'disabled' : 'active'}`}>{t(user.disabled ? 'admin.accountDisabled' : 'admin.accountActive')}</span>
                      {user.id === currentUserId && <span className="admin-account-self">{t('admin.currentAccount')}</span>}
                    </span></span></td>
                    <td><label className="visually-hidden" htmlFor={`role-${user.id}`}>{t('admin.roleFor', { email: user.email })}</label><select id={`role-${user.id}`} className="admin-select table-select" value={user.role} disabled={user.id === currentUserId} title={user.id === currentUserId ? t('admin.ownRoleLocked') : undefined} onChange={(event) => void updateRole(user.id, event.target.value as UserRole)}><option value="Reader">{t('roles.reader')}</option><option value="Administrator">{t('roles.administrator')}</option></select></td>
                    <td><label className="visually-hidden" htmlFor={`interval-${user.id}`}>{t('admin.intervalFor', { email: user.email })}</label><select id={`interval-${user.id}`} className="admin-select table-select" value={user.refreshIntervalMinutes === null ? '' : String(user.refreshIntervalMinutes)} onChange={(event) => void updateUserInterval(user.id, event.target.value)}><option value="">{t('admin.defaultInterval', { minutes: settings.refreshIntervalMinutes })}</option>{intervalOptions(user.refreshIntervalMinutes).map((value) => <option key={value} value={value}>{t('admin.minutes', { count: value })}</option>)}</select></td>
                    <td>{accountActions(user)}</td>
                  </tr>)}
                </tbody></table></div>
                {passwordForm()}
                <p className="admin-schedule-notice">{t('admin.scheduleNotice')}</p>
              </section>
            </div>}
          </div>
        </div>
      </>}
    </section>
  );
}
