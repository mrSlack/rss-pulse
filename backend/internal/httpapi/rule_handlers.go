package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/pulse-reader/app/internal/store"
)

func (h *Handler) listRules(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	rules, err := h.store.ListRules(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "rule.load_failed", "Rules could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (h *Handler) createRule(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Term   string `json:"term"`
		Action string `json:"action"`
		FeedID *int64 `json:"feedId"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.Action != store.RuleHide && request.Action != store.RuleRead && request.Action != store.RuleSave {
		writeError(w, http.StatusBadRequest, "rule.action_invalid", "The action must be hide, read, or save.")
		return
	}
	user, _ := currentUser(r)
	rule, err := h.store.CreateRule(r.Context(), user.ID, request.Term, request.Action, request.FeedID)
	if err != nil {
		writeStoreError(w, err, []storeError{
			{store.ErrInvalidStopWord, apiError{http.StatusBadRequest, "rule.term_invalid", "A word or phrase must contain 1 to 80 letters or digits."}},
			{store.ErrNotFound, errFeedNotFound},
			{store.ErrDuplicate, apiError{http.StatusConflict, "rule.exists", "This rule already exists."}},
			{store.ErrRuleLimitReached, apiError{http.StatusConflict, "rule.limit_reached", "You can have up to 50 rules."}},
		}, apiError{http.StatusInternalServerError, "rule.create_failed", "The rule could not be saved."})
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

func (h *Handler) deleteRule(w http.ResponseWriter, r *http.Request) {
	ruleID, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || ruleID == nil {
		writeError(w, http.StatusBadRequest, "rule.id_invalid", "The rule ID is invalid.")
		return
	}
	user, _ := currentUser(r)
	if err := h.store.DeleteRule(r.Context(), user.ID, *ruleID); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, apiError{http.StatusNotFound, "rule.not_found", "The rule could not be found."}}},
			apiError{http.StatusInternalServerError, "rule.delete_failed", "The rule could not be deleted."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
