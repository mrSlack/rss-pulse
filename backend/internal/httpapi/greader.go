package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/pulse-reader/app/internal/auth"
	"github.com/pulse-reader/app/internal/metrics"
	"github.com/pulse-reader/app/internal/store"
)

// The Google Reader compatible API lets feed reader apps synchronize with Pulse. Its
// routes accept only app passwords, in the Authorization header: never the session cookie
// (so they need no same-origin check) and never the account password.
//
// Protocol: https://github.com/mihaip/google-reader-api, and the behavior apps rely on in
// FreshRSS and Miniflux. Errors are plain text because apps do not read them.

const (
	greaderPrefix     = "/api/greader/"
	greaderState      = "user/-/state/com.google/"
	greaderLabel      = "user/-/label/"
	greaderLongItemID = "tag:google.com,2005:reader/item/"

	greaderDefaultItems = 20
	greaderMaxIDs       = 10000
	greaderMaxItems     = 250
	greaderMaxBody      = 1 << 20
)

type jsonObject = map[string]any

func greaderError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = fmt.Fprintln(w, message)
}

func greaderOK(w http.ResponseWriter) {
	greaderError(w, http.StatusOK, "OK")
}

func (h *Handler) greaderFailed(w http.ResponseWriter, r *http.Request, err error) {
	h.logger.ErrorContext(r.Context(), "reader app request failed", slog.String("route", chi.RouteContext(r.Context()).RoutePattern()), slog.String("error", err.Error()))
	greaderError(w, http.StatusInternalServerError, "Internal error")
}

// greaderForm parses query and body parameters and rejects NUL, which PostgreSQL text
// cannot hold.
func greaderForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, greaderMaxBody)
	if err := r.ParseForm(); err != nil {
		greaderError(w, http.StatusBadRequest, "Invalid form data")
		return false
	}
	for _, values := range r.Form {
		for _, value := range values {
			if strings.ContainsRune(value, 0) || !utf8.ValidString(value) {
				greaderError(w, http.StatusBadRequest, "Invalid form data")
				return false
			}
		}
	}
	return true
}

func (h *Handler) authenticateApp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), "auth=")
		if !strings.EqualFold(strings.TrimSpace(scheme), "GoogleLogin") || token == "" {
			greaderUnauthorized(w)
			return
		}
		user, err := h.store.UserForAppPassword(r.Context(), auth.HashAppPassword(token))
		if errors.Is(err, store.ErrNotFound) {
			greaderUnauthorized(w)
			return
		}
		if err != nil {
			h.greaderFailed(w, r, err)
			return
		}
		setLoggedUser(r, user.ID)
		if !greaderForm(w, r) {
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionUserKey{}, user)))
	})
}

func greaderUnauthorized(w http.ResponseWriter) {
	w.Header().Set("X-Reader-Google-Bad-Token", "true")
	greaderError(w, http.StatusUnauthorized, "Unauthorized")
}

// greaderLogin exchanges an e-mail address and an app password for the token of the
// Authorization header, which is the app password itself: it is random, revocable, and
// the app stores it either way. Attempts count toward the per-address sign-in limit;
// failures have their own account key, so they never lock the account's sign-in.
func (h *Handler) greaderLogin(w http.ResponseWriter, r *http.Request) {
	outcome := metrics.SignInFailure
	defer func() { h.metrics.ObserveSignIn(outcome) }()
	if !greaderForm(w, r) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("Email")))
	password := r.PostForm.Get("Passwd")
	if !validEmail(email) || password == "" {
		greaderError(w, http.StatusUnauthorized, "Error=BadAuthentication")
		return
	}
	attempt, wait, err := h.loginLimiter.begin(r.Context(), clientIP(r, h.trustedProxies), "app-password:"+email)
	if err != nil {
		outcome = metrics.SignInError
		h.greaderFailed(w, r, err)
		return
	}
	if wait > 0 {
		outcome = metrics.SignInRateLimited
		w.Header().Set("Retry-After", retryAfterSeconds(wait))
		greaderError(w, http.StatusTooManyRequests, "Error=ServiceUnavailable")
		return
	}
	user, err := h.store.UserForAppPassword(r.Context(), auth.HashAppPassword(password))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		h.loginLimiter.cancel(r.Context(), attempt)
		outcome = metrics.SignInError
		h.greaderFailed(w, r, err)
		return
	}
	if err != nil || strings.ToLower(user.Email) != email {
		greaderError(w, http.StatusUnauthorized, "Error=BadAuthentication")
		return
	}
	h.loginLimiter.succeed(r.Context(), attempt)
	outcome = metrics.SignInSuccess
	token := strings.TrimSpace(password)
	w.Header().Set("Cache-Control", "no-store")
	if r.Form.Get("output") == "json" {
		writeJSON(w, http.StatusOK, jsonObject{"SID": token, "LSID": token, "Auth": token})
		return
	}
	greaderError(w, http.StatusOK, "SID="+token+"\nLSID="+token+"\nAuth="+token)
}

// greaderToken answers the request for a token against cross-site requests. The header
// already prevents those, so writes do not check it.
func (h *Handler) greaderToken(w http.ResponseWriter, _ *http.Request) {
	greaderError(w, http.StatusOK, strings.Repeat("0", 57))
}

func (h *Handler) greaderUserInfo(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	id := strconv.FormatInt(user.ID, 10)
	writeJSON(w, http.StatusOK, jsonObject{"userId": id, "userProfileId": id, "userName": user.Email, "userEmail": user.Email})
}

func greaderFeedID(id int64) string { return "feed/" + strconv.FormatInt(id, 10) }

func greaderFolder(name string) jsonObject {
	return jsonObject{"id": greaderLabel + name, "label": name, "type": "folder"}
}

func (h *Handler) greaderSubscriptions(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	subscriptions, err := h.store.ListFeedsForUser(r.Context(), user.ID)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	result := make([]jsonObject, 0, len(subscriptions))
	for _, feed := range subscriptions {
		categories := []jsonObject{}
		if feed.FolderName != nil {
			categories = append(categories, greaderFolder(*feed.FolderName))
		}
		result = append(result, jsonObject{"id": greaderFeedID(feed.ID), "title": feed.Title, "categories": categories, "url": feed.URL, "htmlUrl": feed.SiteURL, "iconUrl": ""})
	}
	writeJSON(w, http.StatusOK, jsonObject{"subscriptions": result})
}

func (h *Handler) greaderTags(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	folders, err := h.store.ListFoldersForUser(r.Context(), user.ID)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	tags := []jsonObject{{"id": greaderState + "starred"}}
	for _, folder := range folders {
		tags = append(tags, greaderFolder(folder.Name))
	}
	writeJSON(w, http.StatusOK, jsonObject{"tags": tags})
}

func (h *Handler) greaderUnreadCounts(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	subscriptions, err := h.store.ListFeedsForUser(r.Context(), user.ID)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	newest, err := h.store.NewestArticleTimes(r.Context(), user.ID)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	type counter struct {
		unread int
		newest time.Time
	}
	var ids []string
	counters := map[string]*counter{}
	add := func(id string, feed store.Feed) {
		current := counters[id]
		if current == nil {
			current = &counter{newest: time.Unix(0, 0)}
			counters[id] = current
			ids = append(ids, id)
		}
		current.unread += feed.UnreadCount
		if arrived := newest[feed.ID]; arrived.After(current.newest) {
			current.newest = arrived
		}
	}
	all := greaderState + "reading-list"
	counters[all] = &counter{newest: time.Unix(0, 0)}
	for _, feed := range subscriptions {
		add(greaderFeedID(feed.ID), feed)
		if feed.FolderName != nil {
			add(greaderLabel+*feed.FolderName, feed)
		}
		add(all, feed)
	}
	counts := []jsonObject{}
	for _, id := range append(ids, all) {
		counts = append(counts, jsonObject{"id": id, "count": counters[id].unread, "newestItemTimestampUsec": strconv.FormatInt(counters[id].newest.UnixMicro(), 10)})
	}
	writeJSON(w, http.StatusOK, jsonObject{"max": counters[all].unread, "unreadcounts": counts})
}

var greaderUserStream = regexp.MustCompile(`^user/[^/]+/(?:state/com\.google/([a-z-]+)|label/(.+))$`)

var errGreaderStream = errors.New("unknown stream")

// greaderStream selects what a stream ID stands for in query. The user part of an ID is
// "-" or a user number; the token decides whose library is used.
func (h *Handler) greaderStream(ctx context.Context, userID int64, id string, query *store.StreamQuery) error {
	if rest, ok := strings.CutPrefix(id, "feed/"); ok {
		feedID, err := strconv.ParseInt(rest, 10, 64)
		if err != nil || feedID < 1 {
			return errGreaderStream
		}
		query.FeedID = &feedID
		return nil
	}
	match := greaderUserStream.FindStringSubmatch(id)
	if match == nil {
		return errGreaderStream
	}
	yes, no := true, false
	switch match[1] {
	case "reading-list":
	case "starred":
		query.Saved = &yes
	case "read":
		query.Read = &yes
	case "unread", "kept-unread":
		query.Read = &no
	case "":
		folder, err := h.greaderFindFolder(ctx, userID, match[2])
		if err != nil {
			return err
		}
		if folder == nil {
			return errGreaderStream
		}
		query.FolderID = &folder.ID
	default:
		return errGreaderStream
	}
	return nil
}

func (h *Handler) greaderFindFolder(ctx context.Context, userID int64, name string) (*store.Folder, error) {
	folders, err := h.store.ListFoldersForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		if strings.EqualFold(folder.Name, strings.TrimSpace(name)) {
			return &folder, nil
		}
	}
	return nil, nil
}

// greaderTime parses a Unix time, which apps send in seconds, milliseconds or
// microseconds. Zero and an absent value mean no limit.
func greaderTime(raw string) (*time.Time, bool) {
	if raw == "" || raw == "0" {
		return nil, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 || value > 1e16 {
		return nil, false
	}
	var result time.Time
	switch {
	case value >= 1e14:
		result = time.UnixMicro(value)
	case value >= 1e11:
		result = time.UnixMilli(value)
	default:
		result = time.Unix(value, 0)
	}
	return &result, true
}

// greaderQuery reads the parameters shared by the stream requests: n (count), r=o (oldest
// first), ot and nt (time limits), it and xt (states to include and exclude), and c (the
// continuation, the last article ID of the previous page).
func (h *Handler) greaderQuery(w http.ResponseWriter, r *http.Request, stream string, maxItems int) (store.StreamQuery, bool) {
	user, _ := currentUser(r)
	query := store.StreamQuery{Limit: greaderDefaultItems, OldestFirst: r.Form.Get("r") == "o"}
	bad := func(message string) (store.StreamQuery, bool) {
		greaderError(w, http.StatusBadRequest, message)
		return store.StreamQuery{}, false
	}
	if raw := r.Form.Get("n"); raw != "" {
		count, err := strconv.Atoi(raw)
		if err != nil || count < 1 {
			return bad("Invalid count")
		}
		query.Limit = min(count, maxItems)
	}
	if raw := r.Form.Get("c"); raw != "" {
		after, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || after < 0 {
			return bad("Invalid continuation")
		}
		query.After = after
	}
	var sinceOK, untilOK bool
	query.Since, sinceOK = greaderTime(r.Form.Get("ot"))
	query.Until, untilOK = greaderTime(r.Form.Get("nt"))
	if !sinceOK || !untilOK {
		return bad("Invalid time")
	}
	include := append([]string{stream}, r.Form["it"]...)
	for _, id := range include {
		if id == "" {
			continue
		}
		if err := h.greaderStream(r.Context(), user.ID, id, &query); errors.Is(err, errGreaderStream) {
			return bad("Unknown stream")
		} else if err != nil {
			h.greaderFailed(w, r, err)
			return store.StreamQuery{}, false
		}
	}
	for _, id := range r.Form["xt"] {
		var excluded store.StreamQuery
		if match := greaderUserStream.FindStringSubmatch(id); match == nil || match[1] == "" {
			return bad("Unsupported exclusion")
		}
		if err := h.greaderStream(r.Context(), user.ID, id, &excluded); err != nil {
			return bad("Unsupported exclusion")
		}
		if excluded.Read != nil {
			read := !*excluded.Read
			query.Read = &read
		}
		if excluded.Saved != nil {
			saved := !*excluded.Saved
			query.Saved = &saved
		}
	}
	return query, true
}

func (h *Handler) greaderItemIDs(w http.ResponseWriter, r *http.Request) {
	query, ok := h.greaderQuery(w, r, r.Form.Get("s"), greaderMaxIDs)
	if !ok {
		return
	}
	user, _ := currentUser(r)
	refs, more, err := h.store.ListStreamRefs(r.Context(), user.ID, query)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	items := make([]jsonObject, 0, len(refs))
	for _, ref := range refs {
		items = append(items, jsonObject{"id": strconv.FormatInt(ref.ID, 10), "directStreamIds": []string{greaderFeedID(ref.FeedID)}, "timestampUsec": strconv.FormatInt(ref.CreatedAt.UnixMicro(), 10)})
	}
	response := jsonObject{"itemRefs": items}
	if more {
		response["continuation"] = strconv.FormatInt(refs[len(refs)-1].ID, 10)
	}
	writeJSON(w, http.StatusOK, response)
}

// greaderStreamContents handles stream/contents/<stream ID>, where the stream ID is part
// of the path and may be percent-encoded.
func (h *Handler) greaderStreamContents(w http.ResponseWriter, r *http.Request) {
	stream := chi.URLParam(r, "*")
	if r.URL.RawPath != "" {
		decoded, err := url.PathUnescape(stream)
		if err != nil || strings.ContainsRune(decoded, 0) || !utf8.ValidString(decoded) {
			greaderError(w, http.StatusBadRequest, "Unknown stream")
			return
		}
		stream = decoded
	}
	if stream == "" {
		stream = r.Form.Get("s")
	}
	if stream == "" {
		stream = greaderState + "reading-list"
	}
	query, ok := h.greaderQuery(w, r, stream, greaderMaxItems)
	if !ok {
		return
	}
	user, _ := currentUser(r)
	refs, more, err := h.store.ListStreamRefs(r.Context(), user.ID, query)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	ids := make([]int64, len(refs))
	for index, ref := range refs {
		ids[index] = ref.ID
	}
	continuation := ""
	if more {
		continuation = strconv.FormatInt(ids[len(ids)-1], 10)
	}
	h.writeGreaderItems(w, r, stream, ids, query.OldestFirst, continuation)
}

func (h *Handler) greaderItemContents(w http.ResponseWriter, r *http.Request) {
	ids, ok := greaderItemIDsParam(w, r)
	if !ok {
		return
	}
	h.writeGreaderItems(w, r, greaderState+"reading-list", ids, r.Form.Get("r") == "o", "")
}

func (h *Handler) writeGreaderItems(w http.ResponseWriter, r *http.Request, stream string, ids []int64, oldestFirst bool, continuation string) {
	user, _ := currentUser(r)
	articles, err := h.store.StreamItems(r.Context(), user.ID, ids, oldestFirst)
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	items := make([]jsonObject, 0, len(articles))
	for _, article := range articles {
		categories := []string{greaderState + "reading-list"}
		if article.IsRead {
			categories = append(categories, greaderState+"read")
		}
		if article.IsSaved {
			categories = append(categories, greaderState+"starred")
		}
		if article.FolderName != nil {
			categories = append(categories, greaderLabel+*article.FolderName)
		}
		enclosures := []jsonObject{}
		if media := article.Enclosure; media != nil {
			// Apps read either name.
			enclosures = append(enclosures, jsonObject{"href": media.URL, "url": media.URL, "type": media.Type})
		}
		content := jsonObject{"direction": "ltr", "content": article.Summary}
		items = append(items, jsonObject{
			"id":            fmt.Sprintf(greaderLongItemID+"%016x", article.ID),
			"title":         article.Title,
			"author":        "",
			"categories":    categories,
			"published":     article.PublishedAt.Unix(),
			"updated":       article.PublishedAt.Unix(),
			"crawlTimeMsec": strconv.FormatInt(article.CreatedAt.UnixMilli(), 10),
			"timestampUsec": strconv.FormatInt(article.CreatedAt.UnixMicro(), 10),
			"canonical":     []jsonObject{{"href": article.URL}},
			"alternate":     []jsonObject{{"href": article.URL, "type": "text/html"}},
			"summary":       content,
			"content":       content,
			"enclosure":     enclosures,
			"origin":        jsonObject{"streamId": greaderFeedID(article.FeedID), "title": article.FeedTitle, "htmlUrl": article.SiteURL},
		})
	}
	response := jsonObject{"direction": "ltr", "id": stream, "title": "Pulse", "updated": time.Now().Unix(), "items": items}
	if continuation != "" {
		response["continuation"] = continuation
	}
	writeJSON(w, http.StatusOK, response)
}

// parseGreaderItemID accepts the long form (hexadecimal, with or without padding), the
// 16-digit hexadecimal form without its prefix, and the decimal form.
func parseGreaderItemID(raw string) (int64, bool) {
	value, base := raw, 10
	if hexadecimal, ok := strings.CutPrefix(raw, greaderLongItemID); ok {
		value, base = hexadecimal, 16
	} else if len(raw) == 16 {
		base = 16
	}
	id, err := strconv.ParseUint(value, base, 63)
	return int64(id), err == nil && id > 0
}

func greaderItemIDsParam(w http.ResponseWriter, r *http.Request) ([]int64, bool) {
	raw := r.Form["i"]
	if len(raw) == 0 || len(raw) > greaderMaxIDs {
		greaderError(w, http.StatusBadRequest, "Between 1 and 10000 items are required")
		return nil, false
	}
	ids := make([]int64, len(raw))
	for index, value := range raw {
		id, ok := parseGreaderItemID(value)
		if !ok {
			greaderError(w, http.StatusBadRequest, "Invalid item ID")
			return nil, false
		}
		ids[index] = id
	}
	return ids, true
}

// greaderEditTag adds (a) and removes (r) the read and starred states of items. Other
// Google states have no counterpart and are ignored; labels on single articles do not
// exist in Pulse and are refused.
func (h *Handler) greaderEditTag(w http.ResponseWriter, r *http.Request) {
	ids, ok := greaderItemIDsParam(w, r)
	if !ok {
		return
	}
	var isRead, isSaved *bool
	for _, change := range []struct {
		tags []string
		add  bool
	}{{r.Form["r"], false}, {r.Form["a"], true}} {
		for _, tag := range change.tags {
			if tag == "" {
				continue
			}
			match := greaderUserStream.FindStringSubmatch(tag)
			if match == nil || match[1] == "" {
				greaderError(w, http.StatusBadRequest, "Unsupported tag")
				return
			}
			value := change.add
			switch match[1] {
			case "read":
				isRead = &value
			case "kept-unread", "unread":
				if change.add {
					read := false
					isRead = &read
				}
			case "starred":
				isSaved = &value
			}
		}
	}
	if isRead != nil || isSaved != nil {
		user, _ := currentUser(r)
		if err := h.store.SetArticleStatesForUser(r.Context(), user.ID, ids, isRead, isSaved); err != nil {
			h.greaderFailed(w, r, err)
			return
		}
	}
	greaderOK(w)
}

// greaderMarkAllRead marks a stream read up to ts, the time the app last synchronized.
func (h *Handler) greaderMarkAllRead(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	var query store.StreamQuery
	if err := h.greaderStream(r.Context(), user.ID, r.Form.Get("s"), &query); errors.Is(err, errGreaderStream) || query.Read != nil {
		greaderError(w, http.StatusBadRequest, "Unknown stream")
		return
	} else if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	until, ok := greaderTime(r.Form.Get("ts"))
	if !ok {
		greaderError(w, http.StatusBadRequest, "Invalid time")
		return
	}
	if until == nil {
		now := time.Now()
		until = &now
	}
	filter := store.ArticleFilter{Filter: "all", FeedID: query.FeedID, FolderID: query.FolderID}
	if query.Saved != nil {
		filter.Filter = "saved"
	}
	if _, err := h.store.MarkArticlesReadForUser(r.Context(), user.ID, filter, store.MarkReadBound{CreatedAt: until}); err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	greaderOK(w)
}

func (h *Handler) greaderRenameTag(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	source := greaderUserStream.FindStringSubmatch(r.Form.Get("s"))
	target := greaderUserStream.FindStringSubmatch(r.Form.Get("dest"))
	if source == nil || source[2] == "" || target == nil || !validFolderName(target[2]) {
		greaderError(w, http.StatusBadRequest, "Invalid label")
		return
	}
	folder, err := h.greaderFindFolder(r.Context(), user.ID, source[2])
	if err != nil {
		h.greaderFailed(w, r, err)
		return
	}
	if folder == nil {
		greaderError(w, http.StatusNotFound, "Unknown label")
		return
	}
	if _, err := h.store.UpdateFolderForUser(r.Context(), user.ID, folder.ID, strings.TrimSpace(target[2]), folder.Color); err != nil {
		h.greaderLibraryError(w, r, err)
		return
	}
	greaderOK(w)
}

func validFolderName(name string) bool {
	name = strings.TrimSpace(name)
	return name != "" && utf8.RuneCountInString(name) <= 60
}

// greaderLibraryError answers 400 when the request caused the error.
func (h *Handler) greaderLibraryError(w http.ResponseWriter, r *http.Request, err error) {
	for _, known := range []error{errGreaderStream, store.ErrNotFound, store.ErrDuplicate, store.ErrInvalidFeedURL, store.ErrFeedLimitReached, store.ErrFeedRequestLimitReached, store.ErrFolderUnavailable} {
		if errors.Is(err, known) {
			greaderError(w, http.StatusBadRequest, known.Error())
			return
		}
	}
	h.greaderFailed(w, r, err)
}

// greaderFolderID returns the folder of a label ID and creates the folder when needed.
func (h *Handler) greaderFolderID(ctx context.Context, userID int64, label string) (*int64, error) {
	match := greaderUserStream.FindStringSubmatch(label)
	if match == nil || !validFolderName(match[2]) {
		return nil, errGreaderStream
	}
	folder, err := h.greaderFindFolder(ctx, userID, match[2])
	if err != nil {
		return nil, err
	}
	if folder == nil {
		created, err := h.store.CreateFolderForUser(ctx, userID, strings.TrimSpace(match[2]), store.DefaultFolderColor)
		if err != nil {
			return nil, err
		}
		folder = &created
	}
	return &folder.ID, nil
}

// greaderEditSubscription subscribes, unsubscribes, renames and moves feeds.
func (h *Handler) greaderEditSubscription(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	streams := r.Form["s"]
	if len(streams) == 0 || len(streams) > 100 {
		greaderError(w, http.StatusBadRequest, "A feed is required")
		return
	}
	title := strings.TrimSpace(r.Form.Get("t"))
	if utf8.RuneCountInString(title) > 120 {
		greaderError(w, http.StatusBadRequest, "The title is too long")
		return
	}
	for _, stream := range streams {
		var err error
		switch r.Form.Get("ac") {
		case "subscribe":
			err = h.greaderSubscribe(r, user.ID, stream, title)
		case "unsubscribe":
			var query store.StreamQuery
			if err = h.greaderStream(r.Context(), user.ID, stream, &query); err == nil && query.FeedID == nil {
				err = errGreaderStream
			}
			if err == nil {
				err = h.store.DeleteFeedForUser(r.Context(), user.ID, *query.FeedID)
			}
		case "edit":
			err = h.greaderUpdateFeed(r, user.ID, stream, title)
		default:
			greaderError(w, http.StatusBadRequest, "Unknown action")
			return
		}
		if err != nil {
			h.greaderLibraryError(w, r, err)
			return
		}
	}
	greaderOK(w)
}

func (h *Handler) greaderSubscribe(r *http.Request, userID int64, stream, title string) error {
	address, ok := strings.CutPrefix(stream, "feed/")
	if !ok || len(address) > 2048 {
		return errGreaderStream
	}
	var folderID *int64
	if label := r.Form.Get("a"); label != "" {
		var err error
		if folderID, err = h.greaderFolderID(r.Context(), userID, label); err != nil {
			return err
		}
	}
	feed, _, err := h.subscribe(r.Context(), userID, address, title, folderID)
	if err != nil || feed == nil || title == "" || title == feed.Title {
		return err
	}
	return h.greaderSaveFeed(r.Context(), userID, *feed, title, folderID)
}

func (h *Handler) greaderUpdateFeed(r *http.Request, userID int64, stream, title string) error {
	var query store.StreamQuery
	if err := h.greaderStream(r.Context(), userID, stream, &query); err != nil {
		return err
	}
	if query.FeedID == nil {
		return errGreaderStream
	}
	subscriptions, err := h.store.ListFeedsForUser(r.Context(), userID)
	if err != nil {
		return err
	}
	for _, feed := range subscriptions {
		if feed.ID != *query.FeedID {
			continue
		}
		if title == "" {
			title = feed.Title
		}
		folderID := feed.FolderID
		// An app moves a feed by adding the new label and removing the old one; a feed
		// has at most one folder, so only removing the current one matters.
		if match := greaderUserStream.FindStringSubmatch(r.Form.Get("r")); match != nil && feed.FolderName != nil && strings.EqualFold(match[2], *feed.FolderName) {
			folderID = nil
		}
		if label := r.Form.Get("a"); label != "" {
			if folderID, err = h.greaderFolderID(r.Context(), userID, label); err != nil {
				return err
			}
		}
		return h.greaderSaveFeed(r.Context(), userID, feed, title, folderID)
	}
	return store.ErrNotFound
}

func (h *Handler) greaderSaveFeed(ctx context.Context, userID int64, feed store.Feed, title string, folderID *int64) error {
	sourceID, _, err := h.store.PrepareFeedUpdate(ctx, userID, feed.ID, feed.URL, folderID)
	if err != nil {
		return err
	}
	_, err = h.store.UpdateFeedForUser(ctx, userID, feed.ID, sourceID, title, folderID)
	return err
}

// greaderQuickAdd subscribes to an address. An address no administrator has approved yet
// becomes a request, as in the web interface, and the app is told that nothing was added.
func (h *Handler) greaderQuickAdd(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	address := strings.TrimPrefix(strings.TrimSpace(r.Form.Get("quickadd")), "feed/")
	if address == "" || len(address) > 2048 {
		greaderError(w, http.StatusBadRequest, "A feed address is required")
		return
	}
	feed, _, err := h.subscribe(r.Context(), user.ID, address, "", nil)
	if err != nil {
		h.greaderLibraryError(w, r, err)
		return
	}
	if feed == nil {
		writeJSON(w, http.StatusOK, jsonObject{"numResults": 0, "query": address, "error": "The feed is waiting for approval by an administrator."})
		return
	}
	writeJSON(w, http.StatusOK, jsonObject{"numResults": 1, "query": address, "streamId": greaderFeedID(feed.ID), "streamName": feed.Title})
}
