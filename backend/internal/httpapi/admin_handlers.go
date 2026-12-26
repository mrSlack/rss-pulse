package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/pulse-reader/app/internal/auth"
	"github.com/pulse-reader/app/internal/feeds"
	"github.com/pulse-reader/app/internal/store"
)

func (h *Handler) listAdminUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.users_load_failed", "Users could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (h *Handler) createAdminUser(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	request.Email = strings.ToLower(strings.TrimSpace(request.Email))
	if !validEmail(request.Email) || len([]rune(request.Password)) < 12 || !validRole(request.Role) {
		writeError(w, http.StatusBadRequest, "admin.user_input_invalid", "Check the email address, password length (at least 12 characters), and selected role.")
		return
	}
	passwordHash, err := auth.HashPassword(request.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.user_create_failed", "The user could not be created.")
		return
	}
	user, err := h.store.CreateUser(r.Context(), request.Email, passwordHash, request.Role)
	if err != nil {
		writeStoreError(w, err, []storeError{{store.ErrDuplicate, apiError{http.StatusConflict, "admin.email_already_exists", "A user with this email address already exists."}}},
			apiError{http.StatusInternalServerError, "admin.user_create_failed", "The user could not be created."})
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (h *Handler) updateAdminUser(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || userID < 1 {
		writeError(w, http.StatusBadRequest, "admin.user_id_invalid", "The user ID is invalid.")
		return
	}
	var request map[string]json.RawMessage
	if !decodeJSON(w, r, &request) {
		return
	}
	var role *string
	if rawRole, exists := request["role"]; exists {
		var value string
		if err := json.Unmarshal(rawRole, &value); err != nil || !validRole(value) {
			writeError(w, http.StatusBadRequest, "admin.role_invalid", "The role must be Administrator or Reader.")
			return
		}
		role = &value
	}
	var interval *int
	updateInterval := false
	if rawInterval, exists := request["refreshIntervalMinutes"]; exists {
		updateInterval = true
		if string(rawInterval) != "null" {
			var value int
			if err := json.Unmarshal(rawInterval, &value); err != nil || value < 5 || value > 1440 {
				writeError(w, http.StatusBadRequest, "admin.user_interval_invalid", "The interval must be between 5 and 1,440 minutes, or inherit the default.")
				return
			}
			interval = &value
		}
	}
	var disabled *bool
	if rawDisabled, exists := request["disabled"]; exists {
		var value bool
		if err := json.Unmarshal(rawDisabled, &value); err != nil || string(rawDisabled) == "null" {
			writeError(w, http.StatusBadRequest, "admin.disabled_invalid", "The disabled flag must be true or false.")
			return
		}
		disabled = &value
	}
	for key := range request {
		if key != "role" && key != "refreshIntervalMinutes" && key != "disabled" {
			writeError(w, http.StatusBadRequest, "admin.user_field_unknown", "The user field is not recognized.")
			return
		}
	}
	if role == nil && !updateInterval && disabled == nil {
		writeError(w, http.StatusBadRequest, "admin.user_update_missing", "Specify a role, refresh interval, or account status.")
		return
	}
	actor, _ := currentUser(r)
	if actor.ID == userID {
		// Administrators cannot lock themselves out: disabling or changing their own role
		// would revoke the session they are using. Another Administrator must do it.
		if disabled != nil && *disabled {
			writeError(w, http.StatusConflict, "admin.cannot_disable_self", "You cannot disable your own account.")
			return
		}
		if role != nil && *role != actor.Role {
			writeError(w, http.StatusConflict, "admin.cannot_change_own_role", "You cannot change your own role.")
			return
		}
	}
	update := store.UserAdminUpdate{Role: role, UpdateInterval: updateInterval, Interval: interval, Disabled: disabled}
	if err := h.store.UpdateUserAdmin(r.Context(), userID, update, actor.ID); err != nil {
		writeStoreError(w, err, []storeError{
			{store.ErrNotFound, errUserNotFound},
			{store.ErrLastAdministrator, apiError{http.StatusConflict, "admin.last_administrator", "The last active Administrator cannot be demoted or disabled. The system must always have at least one active Administrator."}},
		}, apiError{http.StatusInternalServerError, "admin.user_save_failed", "The user could not be saved."})
		return
	}
	users, err := h.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.user_load_failed", "The user could not be loaded.")
		return
	}
	for _, user := range users {
		if user.ID == userID {
			writeJSON(w, http.StatusOK, user)
			return
		}
	}
	errUserNotFound.write(w)
}

// signOutAdminUser revokes every session of a user. Signing yourself out everywhere
// also clears your own session cookie.
func (h *Handler) signOutAdminUser(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || userID < 1 {
		writeError(w, http.StatusBadRequest, "admin.user_id_invalid", "The user ID is invalid.")
		return
	}
	if err := h.store.RevokeUserSessions(r.Context(), userID); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, errUserNotFound}},
			apiError{http.StatusInternalServerError, "admin.user_sign_out_failed", "The user could not be signed out."})
		return
	}
	if actor, _ := currentUser(r); actor.ID == userID {
		h.clearSessionCookie(w)
	}
	w.WriteHeader(http.StatusNoContent)
}

// resetAdminUserPassword sets a password for another user who forgot theirs and ends
// their sessions. Administrators change their own password in the profile, which asks
// for the current one, so a stolen session cannot take the account over.
func (h *Handler) resetAdminUserPassword(w http.ResponseWriter, r *http.Request) {
	userID, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || userID < 1 {
		writeError(w, http.StatusBadRequest, "admin.user_id_invalid", "The user ID is invalid.")
		return
	}
	var request struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if len([]rune(request.Password)) < 12 {
		writeError(w, http.StatusBadRequest, "admin.password_too_short", "The password must contain at least 12 characters.")
		return
	}
	actor, _ := currentUser(r)
	if actor.ID == userID {
		writeError(w, http.StatusConflict, "admin.cannot_reset_own_password", "Change your own password in your profile.")
		return
	}
	passwordHash, err := auth.HashPassword(request.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.password_reset_failed", "The password could not be reset.")
		return
	}
	if err := h.store.ResetUserPassword(r.Context(), userID, passwordHash); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, errUserNotFound}},
			apiError{http.StatusInternalServerError, "admin.password_reset_failed", "The password could not be reset."})
		return
	}
	h.logger.InfoContext(r.Context(), "password reset by administrator", slog.Int64("user_id", userID), slog.Int64("actor_id", actor.ID))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) getAdminSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.store.GetAdminSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.settings_load_failed", "Settings could not be loaded.")
		return
	}
	users, err := h.store.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.users_load_failed", "Users could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"refreshIntervalMinutes": settings.RefreshIntervalMinutes,
		"sharedFeedTTLMinutes":   settings.SharedFeedTTLMinutes,
		"users":                  users,
	})
}

func (h *Handler) updateAdminSettings(w http.ResponseWriter, r *http.Request) {
	var settings store.AdminSettings
	if !decodeJSON(w, r, &settings) {
		return
	}
	if settings.RefreshIntervalMinutes < 5 || settings.RefreshIntervalMinutes > 1440 || settings.SharedFeedTTLMinutes < 5 || settings.SharedFeedTTLMinutes > 1440 {
		writeError(w, http.StatusBadRequest, "admin.intervals_invalid", "Intervals must be between 5 and 1,440 minutes.")
		return
	}
	if err := h.store.UpdateAdminSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusInternalServerError, "admin.settings_save_failed", "Settings could not be saved.")
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h *Handler) listFeedRequests(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, http.StatusBadRequest, "feed.requests_limit_invalid", "The feed request limit must be between 1 and 200.")
			return
		}
		limit = parsed
	}
	var after *store.FeedRequestCursor
	if _, hasAfter := r.URL.Query()["after"]; hasAfter {
		cursor, err := store.DecodeFeedRequestCursor(r.URL.Query().Get("after"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "feed.requests_cursor_invalid", "The feed request page cursor is invalid.")
			return
		}
		after = &cursor
	}
	page, err := h.store.ListPendingFeedRequests(r.Context(), limit, after)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "feed.requests_load_failed", "Feed requests could not be loaded.")
		return
	}
	var nextCursor *string
	if page.Next != nil {
		encoded := store.EncodeFeedRequestCursor(*page.Next)
		nextCursor = &encoded
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": page.Requests, "total": page.Total, "nextCursor": nextCursor})
}

// previewFeedRequest loads the requested address once, because an administrator asked
// for it, and reports what it serves. Nothing is stored or approved. A failed download
// is a result, not an API error: its reason helps to decide.
func (h *Handler) previewFeedRequest(w http.ResponseWriter, r *http.Request) {
	requestID, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || requestID == nil {
		writeError(w, http.StatusBadRequest, "feed.request_id_invalid", "The feed request ID is invalid.")
		return
	}
	address, err := h.store.FeedRequestURL(r.Context(), *requestID)
	if err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, errFeedRequestNotFound}},
			apiError{http.StatusInternalServerError, "feed.request_preview_failed", "The feed request could not be checked."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), feeds.PreviewTimeout)
	defer cancel()
	result := struct {
		feeds.Preview
		Problem string `json:"problem"`
	}{}
	result.Preview, err = h.previewFeed(ctx, address)
	if err != nil {
		result.Preview = feeds.Preview{URL: address, Articles: []string{}, Candidates: []feeds.FeedCandidate{}}
		result.Problem = err.Error()
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) approveFeedRequest(w http.ResponseWriter, r *http.Request) {
	requestID, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || requestID == nil {
		writeError(w, http.StatusBadRequest, "feed.request_id_invalid", "The feed request ID is invalid.")
		return
	}
	// The body is optional; url approves another address, such as the feed found on the
	// requested web page.
	var request struct {
		URL string `json:"url"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &request) {
		return
	}
	request.URL = strings.TrimSpace(request.URL)
	if len(request.URL) > 2048 {
		writeError(w, http.StatusBadRequest, "feed.url_too_long", "The feed URL is too long.")
		return
	}
	result, err := h.store.ApproveFeedRequestAs(r.Context(), *requestID, request.URL)
	if err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, errFeedRequestNotFound}, {store.ErrInvalidFeedURL, errFeedURLInvalid}},
			apiError{http.StatusInternalServerError, "feed.request_approve_failed", "The feed request could not be approved."})
		return
	}
	for _, skipped := range result.Skipped {
		h.logger.InfoContext(r.Context(), "feed request approved: requester skipped",
			slog.Int64("feed_request_id", *requestID), slog.Int64("source_id", result.SourceID),
			slog.Int64("skipped_user_id", skipped.UserID), slog.String("reason", skipped.Reason))
	}
	if h.control != nil {
		h.control.RequestCycle()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) rejectFeedRequest(w http.ResponseWriter, r *http.Request) {
	requestID, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || requestID == nil {
		writeError(w, http.StatusBadRequest, "feed.request_id_invalid", "The feed request ID is invalid.")
		return
	}
	if err := h.store.RejectFeedRequest(r.Context(), *requestID); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, errFeedRequestNotFound}},
			apiError{http.StatusInternalServerError, "feed.request_reject_failed", "The feed request could not be rejected."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listFeedStopWords(w http.ResponseWriter, r *http.Request) {
	words, err := h.store.ListStopWords(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.stop_words_load_failed", "The stop-word dictionary could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, words)
}

func (h *Handler) addFeedStopWord(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Term string `json:"term"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	word, err := h.store.AddStopWord(r.Context(), request.Term)
	if err != nil {
		writeStoreError(w, err, []storeError{
			{store.ErrInvalidStopWord, apiError{http.StatusBadRequest, "admin.stop_word_invalid", "A stop word or phrase must contain 1 to 80 letters or digits."}},
			{store.ErrDuplicate, apiError{http.StatusConflict, "admin.stop_word_exists", "That stop word or phrase is already in the dictionary."}},
		}, apiError{http.StatusInternalServerError, "admin.stop_word_add_failed", "The stop word could not be added."})
		return
	}
	writeJSON(w, http.StatusCreated, word)
}

func (h *Handler) deleteFeedStopWord(w http.ResponseWriter, r *http.Request) {
	id, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || id == nil {
		writeError(w, http.StatusBadRequest, "admin.stop_word_id_invalid", "The stop-word ID is invalid.")
		return
	}
	if err := h.store.DeleteStopWord(r.Context(), *id); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, apiError{http.StatusNotFound, "admin.stop_word_not_found", "The stop word was not found."}}},
			apiError{http.StatusInternalServerError, "admin.stop_word_delete_failed", "The stop word could not be deleted."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listBlockedFeedArticles(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 200 {
			writeError(w, http.StatusBadRequest, "admin.blocked_articles_limit_invalid", "The log limit must be between 1 and 200.")
			return
		}
		limit = parsed
	}
	var after *store.BlockedArticleCursor
	if r.URL.Query().Has("after") {
		cursor, err := store.DecodeBlockedArticleCursor(r.URL.Query().Get("after"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "admin.blocked_articles_cursor_invalid", "The log page cursor is invalid.")
			return
		}
		after = &cursor
	}
	items, next, err := h.store.ListBlockedFeedArticlesPage(r.Context(), limit, after)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "admin.blocked_articles_load_failed", "The blocked-article log could not be loaded.")
		return
	}
	var nextCursor *string
	if next != nil {
		encoded := store.EncodeBlockedArticleCursor(*next)
		nextCursor = &encoded
	}
	writeJSON(w, http.StatusOK, map[string]any{"articles": items, "nextCursor": nextCursor})
}

func (h *Handler) allowBlockedFeedArticle(w http.ResponseWriter, r *http.Request) {
	h.moderateBlockedFeedArticle(w, r, true)
}

func (h *Handler) rejectBlockedFeedArticle(w http.ResponseWriter, r *http.Request) {
	h.moderateBlockedFeedArticle(w, r, false)
}

func (h *Handler) moderateBlockedFeedArticle(w http.ResponseWriter, r *http.Request, allow bool) {
	id, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || id == nil {
		writeError(w, http.StatusBadRequest, "admin.blocked_article_id_invalid", "The blocked-article ID is invalid.")
		return
	}
	user, _ := currentUser(r)
	if err := h.store.ModerateBlockedFeedArticle(r.Context(), *id, allow, user.ID); err != nil {
		writeStoreError(w, err, []storeError{
			{store.ErrNotFound, errBlockedArticleUnavailable},
			{store.ErrQuarantineUnavailable, errBlockedArticleUnavailable},
		}, apiError{http.StatusInternalServerError, "admin.blocked_article_moderate_failed", "The blocked article could not be moderated."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validRole(role string) bool { return role == "Administrator" || role == "Reader" }
