package httpapi

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/pulse-reader/app/internal/auth"
	"github.com/pulse-reader/app/internal/store"
)

func (h *Handler) listAppPasswords(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	passwords, err := h.store.ListAppPasswords(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "app_password.load_failed", "App passwords could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, passwords)
}

// createAppPassword returns the generated password once; only its hash is stored.
func (h *Handler) createAppPassword(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &request) {
		return
	}
	name := strings.TrimSpace(request.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		writeError(w, http.StatusBadRequest, "app_password.name_invalid", "The name must contain between 1 and 60 characters.")
		return
	}
	failed := apiError{http.StatusInternalServerError, "app_password.create_failed", "The app password could not be created."}
	password, err := auth.NewAppPassword()
	if err != nil {
		failed.write(w)
		return
	}
	user, _ := currentUser(r)
	created, err := h.store.CreateAppPassword(r.Context(), user.ID, name, auth.HashAppPassword(password))
	if err != nil {
		writeStoreError(w, err, []storeError{
			{store.ErrAppPasswordLimitReached, apiError{http.StatusConflict, "app_password.limit_reached", "You can have up to 20 app passwords."}},
		}, failed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, struct {
		store.AppPassword
		Password string `json:"password"`
	}{created, password})
}

func (h *Handler) deleteAppPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := optionalID(chi.URLParam(r, "id"))
	if !ok || id == nil {
		writeError(w, http.StatusBadRequest, "app_password.id_invalid", "The app password ID is invalid.")
		return
	}
	user, _ := currentUser(r)
	if err := h.store.DeleteAppPassword(r.Context(), user.ID, *id); err != nil {
		writeStoreError(w, err, []storeError{{store.ErrNotFound, apiError{http.StatusNotFound, "app_password.not_found", "The app password could not be found."}}},
			apiError{http.StatusInternalServerError, "app_password.delete_failed", "The app password could not be deleted."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
