import { useTranslation } from 'react-i18next';
import type { Article } from './api';
import { Icon } from './AppChrome';

type Props = {
  article: Article;
  onToggle: () => void;
  /** The larger variant used in the reader toolbar. */
  large?: boolean;
};

/** Heart toggle with the like count (shown only above zero); always visible. */
export function LikeButton({ article, onToggle, large = false }: Props) {
  const { t } = useTranslation();
  const label = article.isLiked ? t('actions.unlike') : t('actions.like');
  return (
    <button
      type="button"
      className={`like-button ${large ? 'large' : ''} ${article.isLiked ? 'liked' : ''}`}
      aria-pressed={article.isLiked}
      aria-label={label}
      title={label}
      onClick={onToggle}
    >
      <Icon name="heart" size={large ? 18 : 14} />
      {article.likeCount > 0 && <span className="like-count">{article.likeCount}</span>}
    </button>
  );
}
