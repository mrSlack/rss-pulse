import { useTranslation } from 'react-i18next';
import type { Article } from './api';
import { Icon } from './AppChrome';

type Props = {
  article: Article;
  onToggle: () => void;
  /** The larger variant used in the reader toolbar. */
  large?: boolean;
};

/**
 * Heart toggle with the like count (shown only above zero); always visible.
 * The accessible name is the constant action plus the visible count
 * ("Like 3"); aria-pressed carries whether the user has liked the article.
 */
export function LikeButton({ article, onToggle, large = false }: Props) {
  const { t } = useTranslation();
  return (
    <button
      type="button"
      className={`like-button ${large ? 'large' : ''} ${article.isLiked ? 'liked' : ''}`}
      aria-pressed={article.isLiked}
      title={article.isLiked ? t('actions.unlike') : t('actions.like')}
      onClick={onToggle}
    >
      <Icon name="heart" size={large ? 18 : 14} />
      <span className="visually-hidden">{t('actions.like')}</span>
      {article.likeCount > 0 && <>{' '}<span className="like-count">{article.likeCount}</span></>}
    </button>
  );
}
