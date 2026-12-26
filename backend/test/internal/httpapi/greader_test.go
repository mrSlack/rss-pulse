package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/httpapi"
	"github.com/pulse-reader/app/internal/store"
	"github.com/pulse-reader/app/internal/syncer"
)

const (
	readingList = "user/-/state/com.google/reading-list"
	readState   = "user/-/state/com.google/read"
	starred     = "user/-/state/com.google/starred"
)

// readerApp sends requests like a native app: no Origin, no cookie, form bodies.
type readerApp struct {
	t       *testing.T
	handler http.Handler
	token   string
}

func (a readerApp) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	a.t.Helper()
	target := "/api/greader/" + path
	body := ""
	if method == http.MethodGet && form != nil {
		target += "?" + form.Encode()
	} else {
		body = form.Encode()
	}
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if a.token != "" {
		request.Header.Set("Authorization", "GoogleLogin auth="+a.token)
	}
	response := httptest.NewRecorder()
	a.handler.ServeHTTP(response, request)
	return response
}

func (a readerApp) get(path string, form url.Values, target any) {
	a.t.Helper()
	response := a.do(http.MethodGet, "reader/api/0/"+path, form)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), target) != nil {
		a.t.Fatalf("GET %s = %d %s", path, response.Code, response.Body.String())
	}
}

func (a readerApp) post(path string, form url.Values) {
	a.t.Helper()
	if response := a.do(http.MethodPost, "reader/api/0/"+path, form); response.Code != http.StatusOK || response.Body.String() != "OK\n" {
		a.t.Fatalf("POST %s = %d %s", path, response.Code, response.Body.String())
	}
}

type itemIDs struct {
	ItemRefs []struct {
		ID            string `json:"id"`
		TimestampUsec string `json:"timestampUsec"`
	} `json:"itemRefs"`
	Continuation string `json:"continuation"`
}

func (a readerApp) ids(form url.Values) (itemIDs, []string) {
	a.t.Helper()
	var page itemIDs
	a.get("stream/items/ids", form, &page)
	ids := []string{}
	for _, ref := range page.ItemRefs {
		ids = append(ids, ref.ID)
	}
	return page, ids
}

type streamItems struct {
	Items []struct {
		ID         string   `json:"id"`
		Title      string   `json:"title"`
		Categories []string `json:"categories"`
		Summary    struct {
			Content string `json:"content"`
		} `json:"summary"`
		Origin struct {
			StreamID string `json:"streamId"`
		} `json:"origin"`
		Enclosure []struct {
			Href string `json:"href"`
		} `json:"enclosure"`
	} `json:"items"`
	Continuation string `json:"continuation"`
}

// greaderFixture subscribes the reader to one feed with n articles; the last one has an
// episode attached.
func greaderFixture(t *testing.T, pool *pgxpool.Pool, repository *store.Store, readerID int64, n int) (sourceID, feedID int64) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO feed_sources (normalized_url,title,url,site_url) VALUES ('https://news.example/rss','News','https://news.example/rss','https://news.example/') RETURNING id`).Scan(&sourceID); err != nil {
		t.Fatal(err)
	}
	feed, err := repository.SubscribeSource(ctx, readerID, sourceID, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := make([]feeds.Item, n)
	for index := range items {
		// Later items are published earlier: apps must see them in order of arrival.
		items[index] = feeds.Item{GUID: fmt.Sprint(index + 1), Title: fmt.Sprintf("Article %d", index+1), URL: fmt.Sprintf("https://news.example/%d", index+1),
			Summary: "<p>Text</p>", PublishedAt: time.Now().Add(-time.Duration(index+1) * time.Hour), HasPublishedAt: true}
	}
	items[n-1].Enclosure = feeds.Enclosure{URL: "https://news.example/episode.mp3", Type: "audio/mpeg"}
	commitItems(t, repository, sourceID, items)
	return sourceID, feed.ID
}

func commitItems(t *testing.T, repository *store.Store, sourceID int64, items []feeds.Item) {
	t.Helper()
	lease, claimed, err := repository.ClaimSource(context.Background(), sourceID, nil)
	if err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	if _, err := repository.CommitSourceRefresh(context.Background(), lease, feeds.Document{Title: "News", SiteURL: "https://news.example/", Items: items}); err != nil {
		t.Fatal(err)
	}
}

func createAppPasswordForTest(t *testing.T, handler http.Handler, cookie *http.Cookie) (int64, string) {
	t.Helper()
	response := authenticatedRequest(t, handler, http.MethodPost, "/api/app-passwords", `{"name":"Phone"}`, cookie)
	var created struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	if response.Code != http.StatusCreated || json.Unmarshal(response.Body.Bytes(), &created) != nil || created.Password == "" {
		t.Fatalf("create app password = %d %s", response.Code, response.Body.String())
	}
	return created.ID, created.Password
}

func TestReaderAppSynchronizesLikeARealClient(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	repository := store.New(pool)
	handler := httpapi.New(repository, syncer.NewControl(), false)
	cookie := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	if _, err := repository.CreateRule(context.Background(), readerID, "article 2", store.RuleHide, nil); err != nil {
		t.Fatal(err)
	}
	_, feedID := greaderFixture(t, pool, repository, readerID, 5)
	stream := fmt.Sprintf("feed/%d", feedID)
	_, password := createAppPasswordForTest(t, handler, cookie)
	app := readerApp{t: t, handler: handler}

	// Sign in; the password may be typed without dashes and in upper case.
	login := app.do(http.MethodPost, "accounts/ClientLogin", url.Values{"Email": {"Reader@example.com"}, "Passwd": {strings.ToUpper(strings.ReplaceAll(password, "-", ""))}})
	for _, line := range strings.Split(login.Body.String(), "\n") {
		if value, ok := strings.CutPrefix(line, "Auth="); ok {
			app.token = value
		}
	}
	if login.Code != http.StatusOK || app.token == "" {
		t.Fatalf("login = %d %s", login.Code, login.Body.String())
	}
	if token := app.do(http.MethodGet, "reader/api/0/token", nil); token.Code != http.StatusOK {
		t.Fatalf("token = %d", token.Code)
	}

	// Move the feed into a new folder and rename it.
	app.post("subscription/edit", url.Values{"ac": {"edit"}, "s": {stream}, "t": {"Daily news"}, "a": {"user/-/label/World & more"}})
	var subscriptions struct {
		Subscriptions []struct {
			ID, Title, HTMLURL string
			Categories         []struct{ ID, Label string }
		}
	}
	app.get("subscription/list", url.Values{"output": {"json"}}, &subscriptions)
	if len(subscriptions.Subscriptions) != 1 || subscriptions.Subscriptions[0].ID != stream || subscriptions.Subscriptions[0].Title != "Daily news" ||
		len(subscriptions.Subscriptions[0].Categories) != 1 || subscriptions.Subscriptions[0].Categories[0].ID != "user/-/label/World & more" {
		t.Fatalf("subscriptions = %+v", subscriptions)
	}

	// Unread IDs in order of arrival, newest first, without the hidden article, in pages.
	first, firstIDs := app.ids(url.Values{"s": {readingList}, "xt": {readState}, "n": {"3"}})
	second, secondIDs := app.ids(url.Values{"s": {readingList}, "xt": {readState}, "n": {"3"}, "c": {first.Continuation}})
	all := append(append([]string{}, firstIDs...), secondIDs...)
	if len(firstIDs) != 3 || len(secondIDs) != 1 || second.Continuation != "" {
		t.Fatalf("pages = %v, %v (%q)", firstIDs, secondIDs, second.Continuation)
	}
	if _, oldest := app.ids(url.Values{"s": {"user/-/label/World & more"}, "r": {"o"}}); len(oldest) != 4 || oldest[0] != all[3] || oldest[3] != all[0] {
		t.Fatalf("oldest first = %v, newest first = %v", oldest, all)
	}

	// The contents come back for every form of ID.
	number := 0
	fmt.Sscan(all[0], &number)
	contents := app.do(http.MethodPost, "reader/api/0/stream/items/contents", url.Values{"i": {fmt.Sprintf("tag:google.com,2005:reader/item/%016x", number), fmt.Sprintf("%016x", number-1), all[2]}})
	var items streamItems
	if contents.Code != http.StatusOK || json.Unmarshal(contents.Body.Bytes(), &items) != nil || len(items.Items) != 3 {
		t.Fatalf("contents = %d %s", contents.Code, contents.Body.String())
	}
	newest := items.Items[0]
	if newest.Title != "Article 5" || newest.Summary.Content != "<p>Text</p>" || newest.Origin.StreamID != stream || len(newest.Enclosure) != 1 || newest.ID != fmt.Sprintf("tag:google.com,2005:reader/item/%016x", number) {
		t.Fatalf("newest item = %+v", newest)
	}

	// The unread counter equals the one of the web interface.
	var counts struct {
		Max          int
		UnreadCounts []struct {
			ID    string
			Count int
		}
	}
	webCount := func() int {
		subscriptions, err := repository.ListFeedsForUser(context.Background(), readerID)
		if err != nil {
			t.Fatal(err)
		}
		return subscriptions[0].UnreadCount
	}
	app.get("unread-count", nil, &counts)
	if counts.Max != 4 || counts.Max != webCount() || len(counts.UnreadCounts) != 3 {
		t.Fatalf("unread counts = %+v, web = %d", counts, webCount())
	}

	// Read and star, then undo.
	app.post("edit-tag", url.Values{"i": {all[0], all[1]}, "a": {readState, starred}, "T": {"x"}})
	app.post("edit-tag", url.Values{"i": {all[1]}, "r": {readState}})
	if _, ids := app.ids(url.Values{"s": {starred}}); len(ids) != 2 {
		t.Errorf("starred = %v", ids)
	}
	if _, ids := app.ids(url.Values{"s": {stream}, "it": {readState}}); len(ids) != 1 || ids[0] != all[0] {
		t.Errorf("read = %v", ids)
	}
	var page streamItems
	app.get("stream/contents/"+url.PathEscape("user/-/label/World & more"), url.Values{"n": {"1"}}, &page)
	if len(page.Items) != 1 || page.Continuation == "" || strings.Join(page.Items[0].Categories, " ") != strings.Join([]string{readingList, readState, starred, "user/-/label/World & more"}, " ") {
		t.Errorf("folder contents = %+v", page)
	}

	// Marking all read keeps what arrived after the app's last synchronization unread.
	app.post("mark-all-as-read", url.Values{"s": {readingList}, "ts": {"1000000"}})
	if webCount() != 3 {
		t.Errorf("an old timestamp marked articles read: %d unread", webCount())
	}
	app.post("mark-all-as-read", url.Values{"s": {stream}, "ts": {first.ItemRefs[0].TimestampUsec}})
	if webCount() != 0 {
		t.Errorf("%d unread after marking all read", webCount())
	}

	app.post("rename-tag", url.Values{"s": {"user/-/label/World & more"}, "dest": {"user/-/label/World"}})
	// An address nobody approved is requested, not fetched or subscribed.
	var added struct{ NumResults int }
	response := app.do(http.MethodPost, "reader/api/0/subscription/quickadd", url.Values{"quickadd": {"https://unknown.example/rss"}})
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &added) != nil || added.NumResults != 0 {
		t.Errorf("quickadd = %d %s", response.Code, response.Body.String())
	}
	var pending int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM feed_requests`).Scan(&pending); err != nil || pending != 1 {
		t.Errorf("pending requests = %d, %v", pending, err)
	}
	app.post("subscription/edit", url.Values{"ac": {"unsubscribe"}, "s": {stream}})
	app.get("subscription/list", nil, &subscriptions)
	if len(subscriptions.Subscriptions) != 0 {
		t.Errorf("subscriptions after unsubscribing = %+v", subscriptions)
	}
}

func TestReaderAppAccessIsLimitedAndRevocable(t *testing.T) {
	pool, _, readerID := isolatedAPIDatabase(t)
	repository := store.New(pool)
	handler := httpapi.New(repository, syncer.NewControl(), false)
	reader := loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
	admin := loginForTest(t, handler, "admin@example.com", "a-long-admin-password", false)
	signIn := func(email, password string) int {
		return readerApp{t: t, handler: handler}.do(http.MethodPost, "accounts/ClientLogin", url.Values{"Email": {email}, "Passwd": {password}}).Code
	}
	works := func(token string) bool {
		return readerApp{t: t, handler: handler, token: token}.do(http.MethodGet, "reader/api/0/user-info", nil).Code == http.StatusOK
	}
	id, password := createAppPasswordForTest(t, handler, reader)
	if code := signIn("reader@example.com", password); code != http.StatusOK {
		t.Fatalf("app password = %d", code)
	}
	if code := signIn("reader@example.com", "a-long-reader-password"); code != http.StatusUnauthorized {
		t.Errorf("account password = %d, want 401", code)
	}
	if code := signIn("admin@example.com", password); code != http.StatusUnauthorized {
		t.Errorf("app password of another user = %d, want 401", code)
	}

	// Neither credential works on the other API.
	cookieOnly := httptest.NewRequest(http.MethodGet, "/api/greader/reader/api/0/user-info", nil)
	cookieOnly.AddCookie(reader)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, cookieOnly)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("session cookie on the app API = %d, want 401", response.Code)
	}
	_, adminPassword := createAppPasswordForTest(t, handler, admin)
	for _, path := range []string{"/api/feeds", "/api/admin/users", "/api/app-passwords"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "GoogleLogin auth="+adminPassword)
		request.AddCookie(&http.Cookie{Name: "pulse_session", Value: adminPassword})
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Errorf("app password on %s = %d, want 401", path, response.Code)
		}
	}

	assertErrorCode(t, authenticatedRequest(t, handler, http.MethodDelete, "/api/app-passwords/"+intString(id), "", admin), http.StatusNotFound, "app_password.not_found")
	if deleted := authenticatedRequest(t, handler, http.MethodDelete, "/api/app-passwords/"+intString(id), "", reader); deleted.Code != http.StatusNoContent || works(password) {
		t.Errorf("delete = %d, still works: %v", deleted.Code, works(password))
	}
	readerPath := "/api/admin/users/" + intString(readerID)
	for name, revoke := range map[string]func() int{
		"sign out everywhere": func() int {
			return authenticatedRequest(t, handler, http.MethodPost, readerPath+"/sign-out", "", admin).Code
		},
		"password reset": func() int {
			return authenticatedRequest(t, handler, http.MethodPost, readerPath+"/password", `{"password":"a-long-reader-password"}`, admin).Code
		},
		"disable": func() int {
			return authenticatedRequest(t, handler, http.MethodPatch, readerPath, `{"disabled":true}`, admin).Code
		},
	} {
		if _, err := pool.Exec(context.Background(), `UPDATE users SET disabled_at=NULL WHERE id=$1`, readerID); err != nil {
			t.Fatal(err)
		}
		_, password := createAppPasswordForTest(t, handler, loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false))
		if !works(password) {
			t.Fatalf("%s: the new app password does not work", name)
		}
		if code := revoke(); code >= 300 || works(password) {
			t.Errorf("%s = %d, app password still works: %v", name, code, works(password))
		}
	}
}

func TestReaderAppSignInIsRateLimitedWithoutLockingTheAccount(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	app := readerApp{t: t, handler: handler}
	for range 10 {
		if code := app.do(http.MethodPost, "accounts/ClientLogin", url.Values{"Email": {"reader@example.com"}, "Passwd": {"wrong"}}).Code; code != http.StatusUnauthorized {
			t.Fatalf("wrong app password = %d", code)
		}
	}
	limited := app.do(http.MethodPost, "accounts/ClientLogin", url.Values{"Email": {"reader@example.com"}, "Passwd": {"wrong"}})
	if limited.Code != http.StatusTooManyRequests || limited.Header().Get("Retry-After") == "" {
		t.Fatalf("eleventh attempt = %d", limited.Code)
	}
	loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false)
}

func TestReaderAppRejectsMalformedRequests(t *testing.T) {
	pool, _, _ := isolatedAPIDatabase(t)
	handler := httpapi.New(store.New(pool), syncer.NewControl(), false)
	_, password := createAppPasswordForTest(t, handler, loginForTest(t, handler, "reader@example.com", "a-long-reader-password", false))
	app := readerApp{t: t, handler: handler, token: password}
	for _, test := range []struct {
		method, path string
		form         url.Values
	}{
		{http.MethodGet, "stream/items/ids", url.Values{"s": {"feed/abc"}}},
		{http.MethodGet, "stream/items/ids", url.Values{"s": {"user/-/label/Missing"}}},
		{http.MethodGet, "stream/items/ids", url.Values{"s": {readingList}, "n": {"-1"}}},
		{http.MethodGet, "stream/items/ids", url.Values{"s": {readingList}, "ot": {"x"}}},
		{http.MethodGet, "stream/contents/user%2F-%2Flabel%2F%00", nil},
		{http.MethodPost, "stream/items/contents", url.Values{"i": {"-5"}}},
		{http.MethodPost, "stream/items/contents", nil},
		{http.MethodPost, "edit-tag", url.Values{"i": {"1"}, "a": {"user/-/label/X"}}},
		{http.MethodPost, "mark-all-as-read", url.Values{}},
		{http.MethodPost, "subscription/edit", url.Values{"ac": {"unsubscribe"}, "s": {"feed/999999"}}},
		{http.MethodPost, "subscription/edit", url.Values{"ac": {"subscribe"}, "s": {"feed/ftp://x.example/rss"}}},
		{http.MethodPost, "subscription/edit", url.Values{"ac": {"subscribe"}, "s": {"feed/https://x.example/rss"}, "a": {"user/-/label/a\x00"}}},
	} {
		if response := app.do(test.method, "reader/api/0/"+test.path, test.form); response.Code != http.StatusBadRequest {
			t.Errorf("%s %s %v = %d %s, want 400", test.method, test.path, test.form, response.Code, response.Body.String())
		}
	}
}
