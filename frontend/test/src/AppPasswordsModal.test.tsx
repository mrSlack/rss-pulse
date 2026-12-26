import { cleanup, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import '../../src/i18n';
import { AppPasswordsModal } from '../../src/AppPasswordsModal';

const apiMock = vi.hoisted(() => ({ getAppPasswords: vi.fn(), createAppPassword: vi.fn(), deleteAppPassword: vi.fn() }));
vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  api: apiMock,
}));

beforeEach(() => vi.resetAllMocks());
afterEach(() => cleanup());

it('shows a new app password once and hides it when it is deleted', async () => {
  const user = userEvent.setup();
  apiMock.getAppPasswords.mockResolvedValue([]);
  apiMock.createAppPassword.mockResolvedValue({ id: 3, name: 'Phone', createdAt: '2026-10-26T09:00:00Z', lastUsedAt: null, password: 'abcde-fghij-kmnpq-rstuv' });
  apiMock.deleteAppPassword.mockResolvedValue(undefined);
  render(<AppPasswordsModal email="reader@example.com" onClose={() => undefined} />);
  expect(screen.getByText(/\/api\/greader$/)).toBeTruthy();
  await user.type(screen.getByLabelText('App or device'), ' Phone ');
  await user.click(screen.getByRole('button', { name: 'Create app password' }));
  expect(apiMock.createAppPassword).toHaveBeenCalledWith('Phone');
  expect(await screen.findByText('abcde-fghij-kmnpq-rstuv')).toBeTruthy();
  await user.click(screen.getByRole('button', { name: 'Delete the app password “Phone”' }));
  await waitFor(() => expect(screen.queryByText('abcde-fghij-kmnpq-rstuv')).toBeNull());
});
