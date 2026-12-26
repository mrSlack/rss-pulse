import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { Feed } from '../../src/api';
import '../../src/i18n';
import { RulesModal } from '../../src/RulesModal';

const apiMock = vi.hoisted(() => ({ getRules: vi.fn(), createRule: vi.fn(), deleteRule: vi.fn() }));
vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  api: apiMock,
}));

const feed: Feed = { id: 4, title: 'Sports', url: 'https://example.com/rss', folderId: null, folderName: null, unreadCount: 0, lastCheckedAt: null, lastError: null };

beforeEach(() => vi.resetAllMocks());
afterEach(() => cleanup());

it('adds a rule for one feed and deletes another', async () => {
  const user = userEvent.setup();
  apiMock.getRules.mockResolvedValue([{ id: 1, term: 'weather', action: 'read', feedId: null }]);
  apiMock.createRule.mockResolvedValue({ id: 2, term: 'football', action: 'save', feedId: 4 });
  apiMock.deleteRule.mockResolvedValue(undefined);
  render(<RulesModal feeds={[feed]} onClose={() => undefined} />);
  await screen.findByText('weather');
  await user.type(screen.getByLabelText('Word or phrase'), 'Football');
  await user.selectOptions(screen.getByLabelText('Action'), 'save');
  await user.selectOptions(screen.getByLabelText('Feed'), 'Sports');
  await user.click(screen.getByRole('button', { name: 'Add rule' }));
  expect(apiMock.createRule).toHaveBeenCalledWith({ term: 'Football', action: 'save', feedId: 4 });
  expect(await screen.findByText('Save for later · Sports')).toBeTruthy();
  await user.click(screen.getByRole('button', { name: 'Delete the rule “weather”' }));
  await waitFor(() => expect(screen.queryByText('weather')).toBeNull());
  expect(apiMock.deleteRule).toHaveBeenCalledWith(1);
});
