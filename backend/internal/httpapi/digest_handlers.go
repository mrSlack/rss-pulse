package httpapi

import (
	"net/http"

	"github.com/pulse-reader/app/internal/digest"
	"github.com/pulse-reader/app/internal/store"
)

// WithDigest offers the e-mail digest to users. Without this option (no mail server is
// configured) it is reported as unavailable.
func WithDigest() Option {
	return func(h *Handler) { h.digestAvailable = true }
}

type digestResponse struct {
	Available bool `json:"available"`
	store.DigestSettings
}

func (h *Handler) getDigest(w http.ResponseWriter, r *http.Request) {
	user, _ := currentUser(r)
	settings, err := h.store.GetDigestSettings(r.Context(), user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "digest.load_failed", "The digest settings could not be loaded.")
		return
	}
	writeJSON(w, http.StatusOK, digestResponse{Available: h.digestAvailable, DigestSettings: settings})
}

func (h *Handler) updateDigest(w http.ResponseWriter, r *http.Request) {
	var settings store.DigestSettings
	if !decodeJSON(w, r, &settings) {
		return
	}
	if settings.Frequency != store.DigestOff && settings.Frequency != store.DigestDaily && settings.Frequency != store.DigestWeekly {
		writeError(w, http.StatusBadRequest, "digest.frequency_invalid", "The frequency must be off, daily, or weekly.")
		return
	}
	if settings.Hour < 0 || settings.Hour > 23 {
		writeError(w, http.StatusBadRequest, "digest.hour_invalid", "The hour must be between 0 and 23.")
		return
	}
	// Turning the digest off always works, also with a time zone this server does not know.
	if settings.Frequency != store.DigestOff {
		if _, ok := digest.LoadZone(settings.TimeZone); !ok {
			writeError(w, http.StatusBadRequest, "digest.time_zone_invalid", "The time zone is not recognized.")
			return
		}
		if !digest.SupportsLanguage(settings.Language) {
			writeError(w, http.StatusBadRequest, "digest.language_invalid", "The language is not supported.")
			return
		}
		if !h.digestAvailable {
			writeError(w, http.StatusConflict, "digest.unavailable", "This server is not set up to send e-mail.")
			return
		}
	}
	user, _ := currentUser(r)
	now := h.now()
	if err := h.store.SaveDigestSettings(r.Context(), user.ID, settings, now, digest.Next(settings, now)); err != nil {
		writeError(w, http.StatusInternalServerError, "digest.save_failed", "The digest settings could not be saved.")
		return
	}
	writeJSON(w, http.StatusOK, digestResponse{Available: h.digestAvailable, DigestSettings: settings})
}
