import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import type { Article } from '../../src/api';
import '../../src/i18n';
import { ReaderPane } from '../../src/ReaderPane';

const article: Article = { id: 1, feedId: 1, feedTitle: 'Pod', feedUrl: 'https://pod.example/rss', title: 'Episode', url: 'https://pod.example/1', summary: '<p>Notes</p>', publishedAt: '2026-10-26T09:00:00Z', isRead: true, isSaved: false, likeCount: 0, isLiked: false };

function show(enclosure?: Article['enclosure']) {
  render(<ReaderPane article={{ ...article, enclosure }} locale="en" onClose={() => undefined} onToggleRead={() => undefined} onToggleSaved={() => undefined} onToggleLiked={() => undefined} />);
}

afterEach(() => cleanup());

it('plays an attached episode without loading it in advance', () => {
  show({ url: 'https://cdn.example/1.mp3', type: 'audio/mpeg' });
  const player = screen.getByLabelText('Audio: Episode');
  expect(player.tagName).toBe('AUDIO');
  expect(player.getAttribute('src')).toBe('https://cdn.example/1.mp3');
  expect(player.getAttribute('preload')).toBe('none');
});

it('hides an image that cannot be loaded', () => {
  render(<ReaderPane article={{ ...article, images: [{ src: '/api/articles/1/images/0a', alt: 'Cover' }] }} locale="en" onClose={() => undefined} onToggleRead={() => undefined} onToggleSaved={() => undefined} onToggleLiked={() => undefined} />);
  const image = screen.getByAltText('Cover');
  expect(image.getAttribute('src')).toBe('/api/articles/1/images/0a');
  fireEvent.error(image);
  expect(image.hidden).toBe(true);
});

it('shows no player for articles without media', () => {
  show(undefined);
  expect(screen.queryByRole('link', { name: 'Open the file in a new tab' })).toBeNull();
});
