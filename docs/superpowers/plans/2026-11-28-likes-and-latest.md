# Likes and Latest View Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Shared article likes and a Latest view that ranks a user's unread articles from the last 7 days by `(likes + 1) × 0.75^age_days`, read from a stored, time-invariant key.

**Architecture:** Migration 021 adds `article_likes`, `articles.like_count`, and `articles.rank_key`. Triggers keep the like count and key exact on every write path. `GET /api/articles?filter=latest` orders by `rank_key` with a rank-kind cursor. `PATCH /api/articles/{id}` sets `isLiked` idempotently. The frontend adds a Latest sidebar entry and a like button.

**Tech Stack:** Go 1.27 + pgx v5, PostgreSQL 18, React + TypeScript + Vite, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-28-likes-and-latest-design.md`

## Global Constraints

- Decay 25% per day: `k = ln(4/3)` per day, defined in exactly one SQL function.
- Key: `rank_key = ln(like_count + 1) + k × epoch_days(LEAST(published_at, created_at))`.
- Latest window: 7 days, on both `published_at` and `created_at` (`>= NOW() - INTERVAL '7 days'`).
- Latest lists only unread, subscribed articles with a non-null `rank_key`, ordered by `rank_key DESC, id DESC`.
- No startup rewrite of `articles`: the `ADD COLUMN`s change only the catalog, and the backfill covers only the 7-day window.
- `isLiked` PATCH is idempotent. The count changes only when a row is actually inserted or deleted.
- Likes do not protect articles from retention.
- Go tests that use only exported APIs live in `backend/test/internal/<pkg>/`. Integration tests use `isolatedPostgres(t)`.
- Update `backend/openapi/openapi.json` for every API change (`openapi_test.go`).
- Locale keys go into `en.json`, `de.json`, `ru.json` together.
- Commits are authored by the user only, with no AI or Co-Authored-By trailers. Use short imperative subjects.
- Go test command (repository root):
  `docker compose -f compose.backend.yml run --rm -e REQUIRE_INTEGRATION=1 api sh -c 'TEST_DATABASE_URL="postgres://$POSTGRES_USER:$POSTGRES_PASSWORD@db:5432/$POSTGRES_DB?sslmode=disable" go test -count=1 ./...'`
  Append `-run <Name> ./test/internal/store/` to narrow it.

## Review Focus

1. **Article re-ingested with a changed date.** The key must follow the new date. Pinned by `TestRankKeyFollowsPublishedAtUpdate` (Task 1).
2. **Rapid double-click on like (two `isLiked: true` PATCHes).** The count must stay at 1. Pinned by `TestSetArticleLikedIsIdempotent` (Task 2).
3. **A like arrives between page loads in Latest.** No article may be lost or duplicated in a way the UI shows. The frontend dedupes by id (existing), and the store test `TestLatestPagingByRankCursor` (Task 3) pins gap-free paging when nothing changes.
4. **A cursor from another view sent with `filter=latest`, or the reverse.** It must be a 400 `article.cursor_invalid`, not a 500. Pinned by `TestLatestRejectsDateCursor` (Task 4).
5. **The Unread toggle pressed in Latest.** Latest is always unread-only, so the toggle is hidden there. Pinned by `latest view hides the unread toggle` (Task 6).

---

### Task 1: Migration 021 — likes table, counter and rank-key triggers

**Files:**
- Create: `backend/internal/store/migrations/021_likes_and_rank.sql`
- Test: `backend/test/internal/store/article_likes_test.go`

**Interfaces:**
- Produces SQL objects:
  - table `article_likes(user_id, article_id, created_at)`, PK `(user_id, article_id)`, both FKs `ON DELETE CASCADE`, index `article_likes_article_idx (article_id)`;
  - columns `articles.like_count INTEGER NOT NULL DEFAULT 0` and `articles.rank_key DOUBLE PRECISION`;
  - function `pulse_rank_key(like_count integer, ranked_at timestamptz) RETURNS double precision`, the only place `k` appears;
  - trigger `articles_rank_key` (BEFORE INSERT OR UPDATE OF published_at, created_at, like_count);
  - triggers `article_likes_count_insert` and `article_likes_count_delete` (AFTER INSERT/DELETE, `like_count ± 1`).

- [ ] **Step 1: Write failing integration tests** in `article_likes_test.go` (package `store_test`). Use a fixture like `newRetentionFixture` (an admin and a reader both subscribed to one source).
  - `TestRankKeyOnInsert`: insert an article with `published_at = created_at = NOW() - 1 day`. `rank_key` must be within 1e-9 of `ln(1) + ln(4/3) × epoch_days`. Compute it in SQL in the test: `SELECT ln(4.0/3.0) * extract(epoch FROM published_at)/86400 FROM articles WHERE id=$1`.
  - `TestRankKeyClampsFutureDate`: `published_at = NOW() + 3 days`, `created_at = NOW()`. The key must equal the key computed from `created_at`.
  - `TestRankKeyFollowsPublishedAtUpdate`: `UPDATE articles SET published_at = published_at - INTERVAL '2 days'`. The key must decrease by `2 × ln(4/3)`, within 1e-9.
  - `TestLikeCountTriggers`: insert likes from admin and reader, so `like_count = 2` and the key rises by `ln(3)`. Delete one like: `like_count = 1`. Delete the reader user: `like_count = 0`.
- [ ] **Step 2: Run the tests:** `-run 'TestRankKey|TestLikeCount' ./test/internal/store/`. Expected: FAIL (column `rank_key` does not exist).
- [ ] **Step 3: Write `021_likes_and_rank.sql`.**
  - Mark `pulse_rank_key` `IMMUTABLE`. Its body is `ln(like_count + 1) + ln(4.0/3.0) * extract(epoch FROM ranked_at) / 86400`, which is pure given its inputs.
  - The trigger function sets `NEW.rank_key := pulse_rank_key(NEW.like_count, LEAST(NEW.published_at, NEW.created_at))`.
  - Add a header comment that points to the spec and explains that changing `k` means redefining the function and recomputing the 7-day window.
  - Backfill with one statement: `UPDATE articles SET rank_key = pulse_rank_key(0, LEAST(published_at, created_at)) WHERE published_at >= NOW() - INTERVAL '7 days' AND created_at >= NOW() - INTERVAL '7 days'`.
  - Create every object with `IF NOT EXISTS` or `CREATE OR REPLACE` where PostgreSQL allows it.
- [ ] **Step 4: Run the tests again.** Expected: PASS. Then run the full Go suite, which must still pass.
- [ ] **Step 5: Commit** with the message `Add article likes table and rank key triggers`.

### Task 2: Store — like state on articles

**Files:**
- Modify: `backend/internal/store/store.go:80-91` (`Article`), `backend/internal/store/user_library.go` (`ListArticlesForUser`, `UpdateArticleForUser`, `GetArticleForUser`)
- Test: `backend/test/internal/store/article_likes_test.go`

**Interfaces:**
- Consumes: Task 1 schema.
- Produces:
  - `Article` gains `LikeCount int \`json:"likeCount"\``, `IsLiked bool \`json:"isLiked"\``, and `RankKey float64 \`json:"-"\``. Scan `RankKey` as `COALESCE(a.rank_key, 0)`.
  - `func (s *Store) UpdateArticleForUser(ctx context.Context, userID, articleID int64, isRead, isSaved, isLiked *bool) (Article, error)`. `isLiked` true runs `INSERT INTO article_likes … ON CONFLICT DO NOTHING`, false runs `DELETE`. It is applied after the existing subscription check, in the same transaction as the state upsert.
  - `IsLiked` is selected as `EXISTS(SELECT 1 FROM article_likes l WHERE l.user_id = uf.user_id AND l.article_id = a.id)`.

- [ ] **Step 1: Write failing tests.**
  - `TestSetArticleLikedIsIdempotent`: like twice, so `LikeCount == 1` and `IsLiked`. Unlike twice, so `LikeCount == 0` and `!IsLiked`.
  - `TestLikeVisibleToOtherSubscriber`: the admin likes. The reader's `GetArticleForUser` returns `LikeCount 1` and `IsLiked false`.
  - `TestLikeRequiresSubscription`: a user without a subscription gets `ErrNotFound` and the count stays 0.
- [ ] **Step 2: Run them.** Expected: FAIL to compile (signature).
- [ ] **Step 3: Implement.** Update all callers of `UpdateArticleForUser` and pass `nil` from the handler for now. Task 4 wires `isLiked`.
- [ ] **Step 4: Run the full Go suite.** Expected: PASS.
- [ ] **Step 5: Commit** with the message `Expose article likes in the store`.

### Task 3: Store — Latest filter and rank cursor

**Files:**
- Modify: `backend/internal/store/mark_read.go` (`ArticleFilter` comment, `newArticleQuery`), `backend/internal/store/article_cursor.go`, `backend/internal/store/user_library.go` (`ListArticlesForUser`)
- Test: `backend/test/internal/store/latest_view_test.go`, `backend/test/internal/store/article_cursor_test.go`

**Interfaces:**
- Produces:
  - `type RankCursor struct { Key float64; ID int64 }`
  - `func EncodeRankCursor(RankCursor) string`: base64url (raw) of `"r:" + strconv.FormatUint(math.Float64bits(Key), 16) + ":" + id`.
  - `func DecodeRankCursor(string) (RankCursor, error)`: the strict canonical round-trip check, like `DecodeArticleCursor`; `ErrInvalidCursor` otherwise. A date cursor fails here, and a rank cursor fails `DecodeArticleCursor` (`"r"` is not an integer).
  - `ListArticlesForUser(ctx, userID, filter, feedID, folderID, query, since, limit, offset, before *ArticleCursor, rankBefore *RankCursor)`. With `filter == "latest"` it orders by `a.rank_key DESC, a.id DESC` and applies `(a.rank_key, a.id) < ($n::float8, $m::bigint)` when `rankBefore != nil`. The `before` cursor is used only for other filters.
  - The `newArticleQuery` `"latest"` case adds the unread condition, both 7-day window conditions, and `a.rank_key IS NOT NULL`. `MarkArticlesRead` then supports Latest unchanged.

- [ ] **Step 1: Write failing tests.**
  - `latest_view_test.go`, `TestLatestOrderFollowsFormula`. Set likes directly with `UPDATE articles SET like_count = …`, so the trigger recomputes the key. Seed:
    - A: 1 day old, 100 likes (score 75.75);
    - B: 2 h old, 10 likes (score ≈ 10.7);
    - C: now, 0 likes (score 1);
    - D: 5 days old, 30 likes (score ≈ 7.36);
    - E: 8 days old, 1000 likes (outside the window);
    - F: like A, but read by the user;
    - G: in an unsubscribed source.

    The expected Latest ids are `[A, B, D, C]`.
  - `TestLatestPagingByRankCursor`: seed 7 articles with equal keys in pairs (same time, same likes). Page with limit 2 through `RankCursor{last.RankKey, last.ID}`. The union of pages equals the single-page list, with no duplicates.
  - `TestMarkReadLatestFilter`: `MarkArticlesRead` with filter `latest` marks A–D. E stays unread.
  - `article_cursor_test.go`: `TestRankCursorRoundTrip` (including the key `-0.5` and a large key), `TestRankCursorRejectsNonCanonical` (bad base64, missing parts, uppercase hex, a date cursor), and `TestDateCursorRejectsRankCursor`.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement** per Interfaces. Update the handler call site with `nil` for `rankBefore`.
- [ ] **Step 4: Run the full Go suite.** Expected: PASS.
- [ ] **Step 5: Commit** with the message `Add the Latest article filter ordered by rank`.

### Task 4: HTTP API and OpenAPI

**Files:**
- Modify: `backend/internal/httpapi/article_handlers.go` (`listArticles`, `updateArticle`), `backend/internal/httpapi/mark_read_handlers.go` (filter validation), `backend/openapi/openapi.json`
- Test: `backend/test/internal/httpapi/latest_test.go`

**Interfaces:**
- Consumes: Tasks 2–3.
- Produces:
  - `filter` accepts `latest` in both handlers.
  - With `latest`, `before` is decoded by `DecodeRankCursor` and `nextCursor` comes from `EncodeRankCursor(RankCursor{last.RankKey, last.ID})`. Other filters keep the date cursor. A wrong-kind cursor returns 400 `article.cursor_invalid`.
  - The PATCH body accepts `isLiked`. `article.update_missing` applies when all three fields are absent.
  - In OpenAPI, the `Article` schema gains `likeCount` (integer) and `isLiked` (boolean), the filter enums (list and mark-read) gain `latest`, and the PATCH body gains `isLiked`.

- [ ] **Step 1: Write failing tests** following `article_paging_test.go`:
  - `TestLatestListsUnreadRankedAndPages`: the full HTTP round trip with limit 1 and `nextCursor`;
  - `TestPatchIsLikedIdempotent`: two PATCHes leave `likeCount` at 1, and the response contains `isLiked: true`;
  - `TestLatestRejectsDateCursor`: a date cursor with `filter=latest` is a 400 `article.cursor_invalid`, and a rank cursor with `filter=all` is a 400 too.
- [ ] **Step 2: Run them.** Expected: FAIL.
- [ ] **Step 3: Implement** the handlers and the OpenAPI changes.
- [ ] **Step 4: Run the full Go suite** (including `openapi_test.go`), then checklist step 1: `docker compose -f compose.backend.yml run --rm api sh -c 'gofmt -l . && go vet ./... && go mod tidy -diff'`. Expected: no output.
- [ ] **Step 5: Commit** with the message `Serve likes and the Latest filter over the API`.

### Task 5: Query plan check

**Files:**
- Modify: `docs/PROJECT.md` ("Performance notes"); optionally `backend/internal/store/migrations/021_likes_and_rank.sql`, only if this task finds that an index helps and 021 is not yet merged or deployed. Otherwise use `022_*.sql`.

- [ ] **Step 1: Load the data.** Load `docs/2026-11-01-performance-baseline.sql` into a scratch database, apply the migrations, and spread `like_count` over a sample of recent articles.
- [ ] **Step 2: Measure the plan.** Run `EXPLAIN (ANALYZE, BUFFERS)` of the Latest list query, as built by `ListArticlesForUser` (copy it from a logged query), for a user with few subscriptions and a user with many. Do it for the first page and for a cursor page.
- [ ] **Step 3: Decide on an index.** If the plan reads more than the window rows or sorts in spill, try the partial index `(feed_source_id, rank_key DESC, id DESC) WHERE rank_key IS NOT NULL` and keep it only if timings improve.
- [ ] **Step 4: Record and commit.** Record the timings, the plan shape, and the decision in `docs/PROJECT.md`. Commit with the message `Record Latest query plan measurements`.

### Task 6: Frontend — like button and Latest view

**Files:**
- Modify:
  - `frontend/src/api.ts`: the `Article` type, the `updateArticle` parameter, and the `filter` union;
  - `frontend/src/LibrarySidebar.tsx`: the `Filter` type and the `filters` list, where `latest` goes first with the existing `sparkle` icon;
  - `frontend/src/AppChrome.tsx`: a new `heart` icon in `iconShapes`;
  - `frontend/src/hooks/useArticleFeed.ts`: `toggleLiked`;
  - `frontend/src/ArticleCard.tsx` and `frontend/src/ReaderPane.tsx`: the like button with its count;
  - `frontend/src/ArticleListPane.tsx`: hide the unread toggle when `filter === 'latest'`;
  - the props wiring in `Reader.tsx`;
  - `frontend/src/styles.css`;
  - `frontend/src/locales/{en,de,ru}.json`.
- Test: `frontend/test/src/useArticleFeed.test.tsx`, `frontend/test/src/AppReaderFeatures.test.tsx`

**Interfaces:**
- Consumes: Task 4 JSON (`likeCount`, `isLiked`, `filter=latest`).
- Produces:
  - `toggleLiked(article: Article): Promise<void>` returned from `useArticleFeed`. It flips `isLiked` and `likeCount ± 1` optimistically, takes `likeCount` and `isLiked` from the PATCH response on success, and on error rolls back and calls `onError(errorMessage(reason, t('errors.articleLike')))`.
  - Locale keys:

    | Key | en | ru | de |
    |---|---|---|---|
    | `filters.latest` | Latest | Последние | Neueste |
    | `actions.like` | Like | Нравится | Gefällt mir |
    | `actions.unlike` | Remove like | Убрать лайк | Gefällt mir entfernen |
    | `errors.articleLike` | The like could not be saved. | Не удалось сохранить лайк. | Das „Gefällt mir“ konnte nicht gespeichert werden. |

- [ ] **Step 1: Write failing tests.**
  - `toggleLiked updates optimistically and rolls back on error`: the count goes 3→4 at once, and 3 again after a rejected PATCH, with an error reported.
  - `latest view requests filter=latest`: selecting the sidebar entry triggers `GET /articles?filter=latest`.
  - `latest view hides the unread toggle`.
  - `like button shows the count and toggles aria-pressed` in the card.
- [ ] **Step 2: Run them:** `docker compose -f compose.frontend.yml exec frontend npm run test -- --run`. Expected: FAIL.
- [ ] **Step 3: Implement.** The like button is a `button` with `aria-pressed={article.isLiked}`, its label taken from `actions.like` or `actions.unlike`, and the count as visible text.
- [ ] **Step 4: Run the frontend checks.** Run checklist step 3 (`npm run lint`, `typecheck`, `test -- --run`, `build`). Expected: zero lint errors and all tests passing.
- [ ] **Step 5: Commit** with the message `Add like button and Latest view to the reader`.

### Task 7: End-to-end test, baselines, handoff

**Files:**
- Modify: `frontend/test/e2e/real-accounts.spec.ts`, the changed snapshot PNGs, `SESSION_HANDOFF.md`

- [ ] **Step 1: Add the Playwright test** `like moves an article up in Latest and opening removes it`. In the real-account flow, open Latest, like the second article, reload, and the article is first. Open it, reload, and it is gone from Latest.
- [ ] **Step 2: Run the end-to-end suite:** `docker compose -f compose.e2e.yml run --build --rm e2e sh -c 'npm ci && npm run test:e2e'`. Visual diffs are expected only from the new sidebar entry and the like buttons.
- [ ] **Step 3: Update and review the baselines.** Run `docker compose -f compose.e2e.yml run --rm e2e sh -c 'npm ci && npm run test:e2e:update'`, then open each changed PNG and check that only the intended elements changed. Rerun the suite, then run `docker compose -f compose.e2e.yml down -v`.
- [ ] **Step 4: Run the full manual pre-merge checklist** (AGENTS.md steps 1–4).
- [ ] **Step 5: Write the handoff and commit.** Prepend a `SESSION_HANDOFF.md` entry: state, verification, deploy note (migration 021, bounded backfill), and the frozen-`k` note. Commit with the message `Add Latest end-to-end test and update baselines`.
