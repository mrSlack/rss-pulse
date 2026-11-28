# Likes and the Latest view — design

Date: 2026-11-28. Status: draft for owner review.

## Intent

Readers can like articles. Likes are shared: every subscriber of a source sees the same
count for an article. A new **Latest** view (ru «Последние», de «Neueste») shows a user's
unread articles from their subscriptions, ranked by likes from all users, with the weight of an
article decaying by 25% per day. Popular articles from feeds the user follows rise above
fresh but unremarkable ones, and an opened article leaves the view.

The owner expects heavy traffic, so Latest must read precomputed, indexable data. It must not
evaluate the ranking formula over all articles on every request.

## Goals

- Like and unlike any article from a subscribed feed, both in the list card and in the reader.
  The total like count is visible next to the button.
- A Latest entry in the sidebar filter row, next to All / Unread / Today / Saved.
- Latest lists only **unread** articles. Opening an article marks it read (existing behaviour,
  `useArticleFeed.ts` `chooseArticle`), so it does not come back to Latest. The existing
  "mark read" button does the same. There is no separate "dismiss from Latest" state.
- The ranking is `score = (likes + 1) × 0.75 ^ age_days`. Age is continuous, not stepped at
  midnight, so 100 likes today give a score of 100 and tomorrow 75, as in the owner's example.
- The order is read from a stored, indexed key. No background job rescores articles.

## Non-goals

- No dislikes, reactions, comments, or per-user "who liked this" lists.
- No personalisation beyond the user's subscriptions and read state.
- Latest is not a public or cross-subscription showcase. Users see only sources they subscribe to.
- No CI changes (owner decision).

## Anti-goals

- A startup migration that rewrites the `articles` table. Migration 016 did this and needed a
  900 s deploy wait.
- A feed with a wrong future date must not pin an article to the top of Latest.
- Like counts must not drift from the actual like rows.

## Product calls (1–2 confirmed by the owner, 3–7 Claude's calls)

1. **"+1" in the formula.** Articles without likes appear in Latest, ordered by freshness.
   Latest is the user's unread stream with popular items boosted, not a likes-only showcase.
   *Confirmed by the owner.*
2. **7-day window.** Latest considers articles published within the last 7 days. After 7 days
   only 13% of the weight remains. The window bounds the work per request. *Confirmed by the
   owner.*
3. Likes toggle: a second click unlikes. The like count is visible to everyone, and the score
   itself is not shown.
4. Likes of **disabled** accounts keep counting. There is no account deletion today. If it is
   added, the cascade is handled by the like-table trigger (below).
5. "Mark all read" works in Latest with the same semantics as in Unread, restricted to the
   Latest filter.
6. Likes do **not** protect an article from retention (`ARTICLE_RETENTION_DAYS`, 180 days);
   saving remains the way to keep an article. Like rows go with the article.
7. Likes are expected to be far rarer than reads. Updating the article row in the like
   transaction is acceptable. If single articles ever see a high like rate, move the counter
   to a separate `article_rank` table; the stored-key design itself stays.

## Approaches considered

- **A. Stored time-invariant rank key (chosen by the owner).** Every score shrinks by the
  same factor over time, so the order does not depend on "now". Ordering by
  `ln(likes + 1) + k × t` with `k = ln(4/3) ≈ 0.28768` per day and `t` = article time in days
  since the epoch is exactly the order of the formula above. The key changes only when the
  like count or the article time changes. It is written in the same transaction and is
  indexable. A displayed score, if ever needed, is `exp(rank_key − k × now_days)`.
- B. Background rescoring every N minutes. Rejected: it rewrites every article in the window
  on each run (bloat, VACUUM load), the order lags by N minutes, and it brings no read-side
  gain over A.
- C. Precomputed Latest list per user. Rejected: rows multiply by users × articles, which is
  too heavy for this project.

With any approach, the subscription join and the unread filter are per user and run at
request time, as for the existing views.

## Data model (migration `021_likes_and_rank.sql`)

- `article_likes (user_id BIGINT REFERENCES users ON DELETE CASCADE, article_id BIGINT
  REFERENCES articles ON DELETE CASCADE, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (user_id, article_id))`. A row means "liked". Likes are kept separate from
  `user_article_states`, so read/save upserts never touch the counter.
- `articles.like_count INTEGER NOT NULL DEFAULT 0` and `articles.rank_key DOUBLE PRECISION`
  (nullable). Both `ADD COLUMN`s change only the catalog and do not rewrite the table.
- **The key is computed in one place.** A `BEFORE INSERT OR UPDATE OF published_at,
  like_count` trigger on `articles` sets the key
  `rank_key = ln(like_count + 1) + k × epoch_days(LEAST(published_at, created_at))`.
  `LEAST(published_at, created_at)` caps future-dated articles at their ingest time. This
  covers ingest inserts, re-ingest updates of `published_at` (`article_ingest.go` lines
  90–93), and quarantine promotion without changing those code paths. A generated column
  is not used because epoch extraction from `timestamptz` is not immutable.
- **The counter is maintained by triggers** on `article_likes`: `AFTER INSERT` adds 1,
  `AFTER DELETE` subtracts 1. This is exact by construction, and it also covers cascade
  deletes from `users`.
- **Backfill:** the migration fills `rank_key` only for articles with `published_at` in the
  last 7 days. That is a bounded `UPDATE` (thousands of rows, not the whole table). Older rows
  keep `NULL` and never qualify for Latest. If any of them is updated, the trigger fills its
  key.
- **The decay rate is frozen into stored keys.** `k` lives in one SQL function. Changing the
  25% means redefining that function and recomputing `rank_key` for the 7-day window, a small
  `UPDATE` that a later migration can run.

## Query and indexing

The Latest filter is `filter=latest` on the existing `GET /api/articles`:
- conditions: subscribed (the existing join), unread, `a.published_at >= NOW() - 7 days AND
  a.created_at >= NOW() - 7 days` (together equal to the clamped time
  `LEAST(published_at, created_at)` being in the window, while the `published_at` part stays
  indexable), `a.rank_key IS NOT NULL`;
- order: `a.rank_key DESC, a.id DESC`.

Expected plan: the 7-day window on the existing `(feed_source_id, published_at DESC, id DESC)`
index bounds the rows (subscriptions × 7 days of articles), then a top-N sort. A global
`rank_key` index would not help a user with few subscriptions, because PostgreSQL would walk
it and discard most rows. The builder must check the plan with `EXPLAIN (ANALYZE, BUFFERS)` on
the performance baseline data set (`docs/2026-11-01-performance-baseline.sql`) for a user with
few and a user with many subscriptions. Add an index (for example `(feed_source_id, rank_key
DESC, id DESC)` partial on non-null keys) only if the plan shows it helps. Record the
measurements in `docs/PROJECT.md` under "Performance notes".

**Paging:** a new cursor kind `(rank_key, id)` for Latest. The float is encoded losslessly
(IEEE-754 bits), in the same strict canonical form as `article_cursor.go`. A cursor of the
wrong kind for the filter is `ErrInvalidCursor`. Keys change when likes arrive between page
loads, so the frontend dedupes by article id on load-more.

## API

- `Article` JSON gains `likeCount` (int) and `isLiked` (bool) in every article response (list,
  get, update). All `Article` scan lists in `user_library.go` are extended.
- `PATCH /api/articles/{id}` accepts `isLiked: true|false`. It is idempotent:
  `INSERT … ON CONFLICT DO NOTHING` or `DELETE`, so repeated calls never double-count. The
  subscription check is the same as for read/save.
- `filter` enum gains `latest` in `GET /api/articles` and `POST /api/articles/mark-read`
  (`mark_read.go` shares the filter builder).
- `backend/openapi/openapi.json` is updated: filter enum, new fields, request body, and any
  new error codes. `openapi_test.go` enforces this.
- The service-worker and stale-data endpoint lists (`staleData.ts`, `sw/policy.ts`) need no
  change: the path stays `/api/articles`.

## Frontend

- `Filter` type and `FILTERS` list in `LibrarySidebar.tsx`: add `latest` with a fitting icon.
  The view title and empty-state text come from locale keys in `en.json`, `de.json`, `ru.json`.
- A like button with count in `ArticleCard.tsx` and `ReaderPane.tsx`. It updates
  optimistically and rolls back on error, like `toggleSaved` in `useArticleFeed.ts`.
- In Latest, an opened or marked-read article behaves as it does in the Unread view today.
- Load-more in Latest dedupes by id.

## Tests (deterministic)

- Store integration: like/unlike idempotency and counter accuracy, including user cascade;
  trigger key on insert, re-ingest date change, and quarantine promotion; the future-date
  clamp; Latest order (a liked older article above a fresh one, per the formula), unread
  exclusion, the 7-day window, subscription scoping, and cursor paging without gaps or
  duplicates.
- Cursor unit tests: round-trip, canonical-form rejection, wrong kind.
- HTTP: `isLiked` PATCH, `filter=latest`, the OpenAPI test.
- Frontend unit: like toggle with rollback, the Latest filter request, dedupe on load-more.
- Playwright: like an article, see it in Latest, open it, and it is gone after reload.
  Baselines change because of the new sidebar item and buttons; update them intentionally
  and review the images.

## Left to the builder

The icon choice, button placement details, the exact SQL function names, whether to add the
optional index (decided by EXPLAIN), and the batch size of the backfill.
