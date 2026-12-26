import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import '../../src/i18n';
import { DigestSettings } from '../../src/DigestSettings';

const apiMock = vi.hoisted(() => ({ getDigest: vi.fn(), updateDigest: vi.fn() }));
vi.mock('../../src/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../../src/api')>()),
  api: apiMock,
}));

const off = { available: true, frequency: 'off', hour: 7, timeZone: 'UTC', language: 'en' };

beforeEach(() => vi.resetAllMocks());
afterEach(() => cleanup());

it('turns the digest on with the time zone of this device', async () => {
  const user = userEvent.setup();
  apiMock.getDigest.mockResolvedValue(off);
  apiMock.updateDigest.mockImplementation((settings: object) => Promise.resolve({ available: true, ...settings }));
  render(<DigestSettings email="reader@example.com" />);
  await user.selectOptions(await screen.findByLabelText('How often'), 'weekly');
  await user.selectOptions(screen.getByLabelText(/^Time/), '18');
  await user.click(screen.getByRole('button', { name: 'Save digest' }));
  expect(apiMock.updateDigest).toHaveBeenCalledWith({ frequency: 'weekly', hour: 18, timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone, language: 'en' });
  expect(await screen.findByText('Digest settings saved.')).toBeTruthy();
});

it('shows the stored time zone until another time is chosen', async () => {
  const user = userEvent.setup();
  apiMock.getDigest.mockResolvedValue({ ...off, frequency: 'daily', timeZone: 'Pacific/Auckland' });
  render(<DigestSettings email="reader@example.com" />);
  await user.selectOptions(await screen.findByLabelText('Time (Pacific/Auckland)'), '9');
  expect(screen.getByLabelText(`Time (${Intl.DateTimeFormat().resolvedOptions().timeZone})`)).toBeTruthy();
});

it('is not offered when the server cannot send e-mail', async () => {
  apiMock.getDigest.mockResolvedValue({ ...off, available: false });
  const { container } = render(<DigestSettings email="reader@example.com" />);
  await Promise.resolve();
  expect(container.childElementCount).toBe(0);
});
