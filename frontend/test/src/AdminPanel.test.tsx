import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { AdminPanel } from '../../src/AdminPanel';

/** One page of the blocked-article log. */
function logPage(articles: unknown[], nextCursor: string | null = null) {
  return { articles, nextCursor };
}

const apiMock = vi.hoisted(() => ({
  getAdminSettings: vi.fn(),
  getFeedRequests: vi.fn(),
  approveFeedRequest: vi.fn(),
  rejectFeedRequest: vi.fn(),
  getStopWords: vi.fn(),
  addStopWord: vi.fn(),
  deleteStopWord: vi.fn(),
  getBlockedFeedArticles: vi.fn(),
  allowBlockedFeedArticle: vi.fn(),
  rejectBlockedFeedArticle: vi.fn(),
  updateAdminSettings: vi.fn(),
  createUser: vi.fn(),
  updateUser: vi.fn(),
  signOutUser: vi.fn(),
  previewFeedRequest: vi.fn(),
  resetUserPassword: vi.fn(),
}));

vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  api: apiMock,
}));

beforeEach(() => {
  vi.resetAllMocks();
  apiMock.getAdminSettings.mockResolvedValue({
    refreshIntervalMinutes: 15,
    sharedFeedTTLMinutes: 15,
    users: [
      { id: 1, email: 'admin@example.com', role: 'Administrator', refreshIntervalMinutes: null },
      { id: 2, email: 'reader@example.com', role: 'Reader', refreshIntervalMinutes: null },
    ],
  });
  apiMock.getFeedRequests.mockResolvedValue({ requests: [], total: 0, nextCursor: null });
  apiMock.approveFeedRequest.mockResolvedValue(undefined);
  apiMock.rejectFeedRequest.mockResolvedValue(undefined);
  apiMock.getStopWords.mockResolvedValue([]);
  apiMock.addStopWord.mockImplementation(async (term: string) => ({ id: 99, term: term.toLowerCase().trim(), createdAt: '2026-10-26T09:00:00Z' }));
  apiMock.deleteStopWord.mockResolvedValue(undefined);
  apiMock.getBlockedFeedArticles.mockResolvedValue(logPage([]));
  apiMock.updateAdminSettings.mockResolvedValue({ refreshIntervalMinutes: 30, sharedFeedTTLMinutes: 45 });
  apiMock.createUser.mockResolvedValue({ id: 3, email: 'new@example.com', role: 'Reader', refreshIntervalMinutes: null });
  apiMock.updateUser.mockResolvedValue({ id: 2, email: 'reader@example.com', role: 'Reader', refreshIntervalMinutes: 60 });
});

afterEach(() => cleanup());

describe('AdminPanel', () => {
  it('labels the scheduler interval and the shared TTL as active', async () => {
    render(<AdminPanel />);
    expect(await screen.findByRole('heading', { name: 'Administration' })).toBeTruthy();
    expect(screen.queryByText('Not active yet')).toBeNull();
    expect(screen.getAllByText('Active now')).toHaveLength(2);
    expect(screen.getByText(/Minimum time between refreshes of a shared source/i)).toBeTruthy();
    expect(screen.getByLabelText('Scheduler interval, minutes')).toBeTruthy();
    expect(screen.getByLabelText('Shared source TTL, minutes')).toBeTruthy();
    expect(screen.queryByRole('heading', { name: 'Users' })).toBeNull();
  });

  it('checks a requested page and approves the feed found on it', async () => {
    const user = userEvent.setup();
    const request = { id: 12, url: 'https://blog.example/', requestedBy: 'reader@example.com', requesters: ['reader@example.com'], folderId: null, folderName: null, title: '', createdAt: '2026-10-26T09:00:00Z' };
    apiMock.getFeedRequests.mockResolvedValue({ requests: [request], total: 1, nextCursor: null });
    apiMock.previewFeedRequest.mockResolvedValue({ url: request.url, isFeed: false, title: 'Blog', articles: [], candidates: [{ url: 'https://blog.example/feed.xml', title: 'Posts' }], problem: '' });
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Feed requests' }));
    await user.click(screen.getByRole('button', { name: 'Check https://blog.example/' }));
    await user.click(await screen.findByRole('button', { name: 'Approve https://blog.example/feed.xml' }));
    expect(apiMock.approveFeedRequest).toHaveBeenCalledWith(12, 'https://blog.example/feed.xml');
  });

  it('loads further pages of the blocked log', async () => {
    const user = userEvent.setup();
    const row = { id: 7, articleTitle: 'First story', articleUrl: '', feedTitle: 'News', feedUrl: 'https://news.example/rss', matchedTerm: 'phrase', status: 'pending', canModerate: true, summary: '', publishedAt: null, lastBlockedAt: '2026-10-26T09:00:00Z' };
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage([row], 'next')).mockResolvedValueOnce(logPage([row, { ...row, id: 8, articleTitle: 'Second story' }]));
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Second story')).toBeTruthy();
    expect(screen.getAllByText('First story')).toHaveLength(1);
    expect(apiMock.getBlockedFeedArticles).toHaveBeenLastCalledWith(undefined, 'next');
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
  });

  it('resets the password of another user only', async () => {
    const user = userEvent.setup();
    apiMock.resetUserPassword.mockResolvedValue(undefined);
    render(<AdminPanel currentUserId={1} />);
    await user.click(await screen.findByRole('button', { name: 'Users' }));
    expect(screen.queryByRole('button', { name: 'Reset password for admin@example.com' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Reset password for reader@example.com' }));
    await user.type(screen.getByLabelText('New password for reader@example.com'), 'a-brand-new-password');
    await user.click(screen.getByRole('button', { name: 'Set password' }));
    expect(apiMock.resetUserPassword).toHaveBeenCalledWith(2, 'a-brand-new-password');
    expect(await screen.findByText('Password reset for reader@example.com.')).toBeTruthy();
  });

  it('creates accounts, saves settings, and changes a user override', async () => {
    const user = userEvent.setup();
    render(<AdminPanel />);

    await user.click(await screen.findByRole('button', { name: 'Users' }));
    await user.type(await screen.findByLabelText('New user email'), 'new@example.com');
    await user.type(screen.getByLabelText('Initial password'), 'a-long-new-password');
    await user.click(screen.getByRole('button', { name: 'Create user' }));
    await waitFor(() => expect(apiMock.createUser).toHaveBeenCalledWith({ email: 'new@example.com', password: 'a-long-new-password', role: 'Reader' }));

    await user.click(screen.getByRole('button', { name: 'Settings' }));
    fireEvent.change(screen.getByLabelText('Scheduler interval, minutes'), { target: { value: '30' } });
    fireEvent.change(screen.getByLabelText('Shared source TTL, minutes'), { target: { value: '45' } });
    await user.click(screen.getByRole('button', { name: 'Save intervals' }));
    await waitFor(() => expect(apiMock.updateAdminSettings).toHaveBeenCalledWith({ refreshIntervalMinutes: 30, sharedFeedTTLMinutes: 45 }));

    await user.click(screen.getByRole('button', { name: 'Users' }));
    await user.selectOptions(screen.getByLabelText('Interval for reader@example.com'), '60');
    await waitFor(() => expect(apiMock.updateUser).toHaveBeenCalledWith(2, { refreshIntervalMinutes: 60 }));
  });

  it('allows administrators to approve pending feed URLs', async () => {
    const user = userEvent.setup();
    apiMock.getFeedRequests.mockResolvedValueOnce({ total: 1, nextCursor: null, requests: [{
      id: 12,
      url: 'https://example.test/rss',
      requestedBy: 'reader@example.com',
      folderId: null,
      folderName: null,
      title: '',
      createdAt: '2026-10-26T09:00:00Z',
    }] });
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Feed requests' }));
    expect(await screen.findByText('https://example.test/rss')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Approve' }));
    await waitFor(() => expect(apiMock.approveFeedRequest).toHaveBeenCalledWith(12));
    expect(await screen.findByText('Feed approved. It will be fetched after approval.')).toBeTruthy();
  });

  it('shows quarantine context and offers both decisions for pending and rejected rows only', async () => {
    const user = userEvent.setup();
    const base = { articleGuid: 'guid', articleUrl: 'https://news.example/story', feedTitle: 'News feed', feedUrl: 'https://news.example/rss', addedBy: 'reader@example.com', matchedTerm: 'phrase', firstBlockedAt: '2026-10-26T09:00:00Z', lastBlockedAt: '2026-10-26T09:00:00Z', summary: '<p>Summary context</p>', publishedAt: '2020-01-02T03:04:05Z', decidedAt: null };
    const initialRows = [
      { ...base, id: 1, articleTitle: 'Pending story', status: 'pending', canModerate: true },
      { ...base, id: 2, articleTitle: 'Rejected story', status: 'rejected', canModerate: true },
      { ...base, id: 3, articleTitle: 'Allowed story', status: 'allowed', canModerate: false },
      { ...base, id: 4, articleTitle: 'Legacy story', status: 'pending', canModerate: false, publishedAt: null, summary: '' },
    ];
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage(initialRows))
      .mockResolvedValueOnce(logPage(initialRows.map((row) => row.id === 1 ? { ...row, status: 'rejected' } : row)))
      .mockResolvedValueOnce(logPage(initialRows.map((row) => row.id === 1 ? { ...row, status: 'rejected' } : row.id === 2 ? { ...row, status: 'allowed', canModerate: false } : row)));
    apiMock.allowBlockedFeedArticle.mockResolvedValue(undefined);
    apiMock.rejectBlockedFeedArticle.mockResolvedValue(undefined);
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    const pending = screen.getByText('Pending story').closest('tr')!;
    const rejected = screen.getByText('Rejected story').closest('tr')!;
    expect(within(pending).getByText('Summary context')).toBeTruthy();
    expect(within(pending).getByText('News feed')).toBeTruthy();
    expect(within(pending).getByText('phrase')).toBeTruthy();
    expect(pending.querySelector('time[datetime="2020-01-02T03:04:05Z"]')).toBeTruthy();
    expect(within(pending).getByText('Pending review')).toBeTruthy();
    expect(within(rejected).getByText('Rejected')).toBeTruthy();
    for (const row of [pending, rejected]) {
      expect(within(row).getByRole('button', { name: 'Allow' })).toBeTruthy();
      expect(within(row).getByRole('button', { name: 'Reject' })).toBeTruthy();
    }
    for (const title of ['Allowed story', 'Legacy story']) {
      expect(within(screen.getByText(title).closest('tr')!).queryByRole('button')).toBeNull();
    }
    expect(screen.getByText('Legacy record: article content is unavailable for moderation.')).toBeTruthy();
    await user.click(within(pending).getByRole('button', { name: 'Reject' }));
    await waitFor(() => expect(apiMock.rejectBlockedFeedArticle).toHaveBeenCalledWith(1));
    expect(within(pending).getByText('Rejected')).toBeTruthy();
    await user.click(within(rejected).getByRole('button', { name: 'Allow' }));
    await waitFor(() => expect(apiMock.allowBlockedFeedArticle).toHaveBeenCalledWith(2));
    expect(within(rejected).getByText('Allowed')).toBeTruthy();
    expect(within(rejected).queryByRole('button')).toBeNull();
  });

  it('preserves the quarantine row and shows an API error when a decision fails', async () => {
    const user = userEvent.setup();
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage([{ id: 7, articleTitle: 'Retry story', articleUrl: '', feedTitle: 'News', feedUrl: 'https://news.example/rss', matchedTerm: 'phrase', status: 'pending', canModerate: true, summary: '', publishedAt: null, lastBlockedAt: '2026-10-26T09:00:00Z' }]));
    apiMock.allowBlockedFeedArticle.mockRejectedValueOnce(new Error('Decision failed. Try again.'));
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    await user.click(screen.getByRole('button', { name: 'Allow' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('Decision failed. Try again.'));
    expect(screen.getByText('Retry story')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Allow' })).toBeTruthy();
    expect(screen.getByText('Pending review')).toBeTruthy();
  });

  it('refetches the bounded queue after allowing an article to show the next pending item', async () => {
    const user = userEvent.setup();
    const row = { id: 7, articleTitle: 'Current story', articleUrl: '', feedTitle: 'News', feedUrl: 'https://news.example/rss', matchedTerm: 'phrase', status: 'pending', canModerate: true, summary: '', publishedAt: null, lastBlockedAt: '2026-10-26T09:00:00Z' };
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage([row])).mockResolvedValueOnce(logPage([{ ...row, id: 8, articleTitle: 'Next pending story' }]));
    apiMock.allowBlockedFeedArticle.mockResolvedValueOnce(undefined);
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    await user.click(screen.getByRole('button', { name: 'Allow' }));
    expect(await screen.findByText('Next pending story')).toBeTruthy();
    expect(screen.queryByText('Current story')).toBeNull();
    expect(screen.getByRole('button', { name: 'Allow' })).toBeTruthy();
  });

  it('keeps a successful decision when refreshing the queue fails', async () => {
    const user = userEvent.setup();
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage([{ id: 7, articleTitle: 'Allowed story', articleUrl: '', feedTitle: 'News', feedUrl: 'https://news.example/rss', matchedTerm: 'phrase', status: 'pending', canModerate: true, summary: '', publishedAt: null, lastBlockedAt: '2026-10-26T09:00:00Z' }])).mockRejectedValueOnce(new Error('Network unavailable'));
    apiMock.allowBlockedFeedArticle.mockResolvedValueOnce(undefined);
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    await user.click(screen.getByRole('button', { name: 'Allow' }));
    expect(await screen.findByRole('alert')).toHaveProperty('textContent', expect.stringContaining('Decision saved, but the article list could not be refreshed. Reload to see the latest queue.'));
    expect(screen.getByText('Article allowed. It is now available to feed subscribers.')).toBeTruthy();
    expect(screen.getByText('Allowed')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Allow' })).toBeNull();
    expect(apiMock.allowBlockedFeedArticle).toHaveBeenCalledTimes(1);
  });

  it('manages blocked words and displays the blocked article audit log', async () => {
    const user = userEvent.setup();
    apiMock.getStopWords.mockResolvedValueOnce([{ id: 4, term: 'порно', createdAt: '2026-10-26T09:00:00Z' }]);
    apiMock.getBlockedFeedArticles.mockResolvedValueOnce(logPage([{
      id: 7,
      articleTitle: 'Blocked story',
      articleUrl: 'https://news.example/story',
      feedTitle: 'News feed',
      feedUrl: 'https://news.example/rss',
      addedBy: 'reader@example.com',
      matchedTerm: 'порно',
      firstBlockedAt: '2026-10-26T09:00:00Z',
      lastBlockedAt: '2026-10-26T09:00:00Z',
    }]));
    render(<AdminPanel />);

    await user.click(await screen.findByRole('button', { name: 'Blocked log' }));
    expect(await screen.findByRole('heading', { name: 'Blocked articles log' })).toBeTruthy();
    expect(screen.getAllByText('reader@example.com').length).toBeGreaterThan(0);
    expect(screen.getAllByText('порно').length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: 'Blocked words' }));
    await user.type(screen.getByLabelText('Word or phrase to block'), 'Bad Phrase');
    await user.click(screen.getByRole('button', { name: 'Add to dictionary' }));
    await waitFor(() => expect(apiMock.addStopWord).toHaveBeenCalledWith('Bad Phrase'));
    expect(await screen.findByText('bad phrase')).toBeTruthy();

    const originalWordRow = screen.getAllByText('порно')[0].closest('tr');
    expect(originalWordRow).toBeTruthy();
    await user.click(within(originalWordRow!).getByRole('button', { name: 'Remove' }));
    await waitFor(() => expect(apiMock.deleteStopWord).toHaveBeenCalledWith(4));
  });
  it('disables and re-enables another account after confirmation', async () => {
    const user = userEvent.setup();
    apiMock.updateUser.mockResolvedValueOnce({ id: 2, email: 'reader@example.com', role: 'Reader', refreshIntervalMinutes: null, disabled: true, disabledAt: '2026-11-01T09:00:00Z' })
      .mockResolvedValueOnce({ id: 2, email: 'reader@example.com', role: 'Reader', refreshIntervalMinutes: null, disabled: false, disabledAt: null });
    render(<AdminPanel currentUserId={1} />);
    await user.click(await screen.findByRole('button', { name: 'Users' }));

    const ownRow = screen.getByText('admin@example.com').closest('tr')!;
    expect(within(ownRow).getByText('This is you')).toBeTruthy();
    expect(within(ownRow).queryByRole('button', { name: /^Disable/ })).toBeNull();
    expect((screen.getByLabelText('Role for admin@example.com') as HTMLSelectElement).disabled).toBe(true);

    const readerRow = screen.getByText('reader@example.com').closest('tr')!;
    expect(within(readerRow).getByText('Active')).toBeTruthy();
    await user.click(within(readerRow).getByRole('button', { name: 'Disable reader@example.com' }));
    expect(apiMock.updateUser).not.toHaveBeenCalled();
    expect(within(readerRow).getByText(/Disable reader@example.com\? They are signed out immediately/)).toBeTruthy();
    await user.click(within(readerRow).getByRole('button', { name: 'Cancel' }));
    expect(apiMock.updateUser).not.toHaveBeenCalled();

    await user.click(within(readerRow).getByRole('button', { name: 'Disable reader@example.com' }));
    await user.click(within(readerRow).getByRole('button', { name: 'Confirm' }));
    await waitFor(() => expect(apiMock.updateUser).toHaveBeenCalledWith(2, { disabled: true }));
    expect(await screen.findByText('Account disabled and signed out.')).toBeTruthy();
    expect(within(readerRow).getByText('Disabled')).toBeTruthy();
    expect(readerRow.className).toContain('admin-user-disabled');
    expect(within(readerRow).queryByRole('button', { name: /Sign out/ })).toBeNull();

    await user.click(within(readerRow).getByRole('button', { name: 'Enable reader@example.com' }));
    await waitFor(() => expect(apiMock.updateUser).toHaveBeenLastCalledWith(2, { disabled: false }));
    expect(await screen.findByText('Account enabled.')).toBeTruthy();
    expect(within(readerRow).getByText('Active')).toBeTruthy();
  });

  it('signs a user out everywhere and returns to sign-in after signing yourself out', async () => {
    const user = userEvent.setup();
    const onSignedOut = vi.fn();
    apiMock.signOutUser.mockResolvedValue(undefined);
    render(<AdminPanel currentUserId={1} onSignedOut={onSignedOut} />);
    await user.click(await screen.findByRole('button', { name: 'Users' }));

    await user.click(screen.getByRole('button', { name: 'Sign out reader@example.com everywhere' }));
    expect(screen.getByText('Sign reader@example.com out on every device?')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Confirm' }));
    await waitFor(() => expect(apiMock.signOutUser).toHaveBeenCalledWith(2));
    expect(await screen.findByText('User signed out on every device.')).toBeTruthy();
    expect(onSignedOut).not.toHaveBeenCalled();

    await user.click(screen.getByRole('button', { name: 'Sign out admin@example.com everywhere' }));
    expect(screen.getByText('Sign yourself out on every device, including this one?')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Confirm' }));
    await waitFor(() => expect(apiMock.signOutUser).toHaveBeenCalledWith(1));
    await waitFor(() => expect(onSignedOut).toHaveBeenCalledTimes(1));
  });

  it('shows the total number of pending requests and loads further pages by cursor', async () => {
    const user = userEvent.setup();
    const pendingRequest = (id: number) => ({
      id, url: `https://pending.example/${id}.xml`, requestedBy: 'reader@example.com', requesters: ['reader@example.com'],
      folderId: null, folderName: null, title: '', createdAt: '2026-10-26T09:00:00Z',
    });
    apiMock.getFeedRequests
      .mockResolvedValueOnce({ total: 3, requests: [pendingRequest(1), pendingRequest(2)], nextCursor: 'after-2' })
      .mockResolvedValueOnce({ total: 2, requests: [pendingRequest(2), pendingRequest(3)], nextCursor: null });
    render(<AdminPanel />);
    const navButton = await screen.findByRole('button', { name: 'Feed requests' });
    await waitFor(() => expect(navButton.textContent).toContain('3'));
    await user.click(navButton);
    expect(await screen.findByText('Showing 2 of 3 pending requests.')).toBeTruthy();

    // Deciding a loaded request does not change where the next page starts.
    await user.click(within(screen.getByText('https://pending.example/1.xml').closest('tr')!).getByRole('button', { name: 'Approve' }));
    await waitFor(() => expect(navButton.textContent).toContain('2'));
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    await waitFor(() => expect(apiMock.getFeedRequests).toHaveBeenLastCalledWith(undefined, 'after-2'));
    expect(await screen.findByText('https://pending.example/3.xml')).toBeTruthy();
    // A request already shown is not duplicated when pages overlap.
    expect(screen.getAllByText('https://pending.example/2.xml')).toHaveLength(1);
    expect(screen.queryByRole('button', { name: 'Load more' })).toBeNull();
    expect(screen.queryByText(/^Showing /)).toBeNull();
  });

  it('offers further pages when every loaded request has been decided', async () => {
    const user = userEvent.setup();
    apiMock.getFeedRequests.mockResolvedValueOnce({ total: 2, nextCursor: 'after-1', requests: [{
      id: 1, url: 'https://pending.example/1.xml', requestedBy: 'reader@example.com', requesters: ['reader@example.com'],
      folderId: null, folderName: null, title: '', createdAt: '2026-10-26T09:00:00Z',
    }] });
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Feed requests' }));
    await user.click(await screen.findByRole('button', { name: 'Reject' }));
    await waitFor(() => expect(apiMock.rejectFeedRequest).toHaveBeenCalledWith(1));
    expect(screen.getByRole('button', { name: 'Load more' })).toBeTruthy();
    expect(screen.queryByText('There are no pending feed requests.')).toBeNull();
  });

  it('lists every requester of a shared feed request', async () => {
    const user = userEvent.setup();
    apiMock.getFeedRequests.mockResolvedValueOnce({ total: 1, nextCursor: null, requests: [{
      id: 14,
      url: 'https://shared.example/rss',
      requestedBy: 'reader@example.com',
      requesters: ['reader@example.com', 'second@example.com'],
      folderId: null,
      folderName: null,
      title: '',
      createdAt: '2026-10-26T09:00:00Z',
    }] });
    render(<AdminPanel />);
    await user.click(await screen.findByRole('button', { name: 'Feed requests' }));
    const row = (await screen.findByText('https://shared.example/rss')).closest('tr')!;
    expect(within(row).getAllByRole('listitem').map((item) => item.textContent)).toEqual(['reader@example.com', 'second@example.com']);
  });
});
