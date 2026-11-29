package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"docompose/internal/auth"
	"docompose/internal/store"
)

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	tokens, err := s.Store.ListAPITokens(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_tokens_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": tokens})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		Name       string   `json:"name"`
		Role       string   `json:"role"`
		StackScope []string `json:"stack_scope"`
		ExpiresAt  string   `json:"expires_at"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Role = strings.TrimSpace(in.Role)
	if in.Name == "" {
		writeError(w, http.StatusBadRequest, "validation", "name is required")
		return
	}
	if in.Role != "admin" && in.Role != "deployer" && in.Role != "viewer" {
		writeError(w, http.StatusBadRequest, "validation", "role must be admin, deployer or viewer")
		return
	}
	if in.StackScope == nil {
		in.StackScope = []string{}
	}
	scopeJSON, _ := json.Marshal(in.StackScope)
	token, err := auth.NewToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_failed", err.Error())
		return
	}
	t, err := s.Store.CreateAPIToken(r.Context(), in.Name, in.Role, string(scopeJSON), auth.HashToken(token), auth.TokenPrefix(token), parseExpiry(in.ExpiresAt))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "api_token": t})
}

func (s *Server) handlePauseToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid token id")
		return
	}
	if err := s.Store.PauseAPIToken(r.Context(), id); err != nil {
		writeTokenError(w, err, "pause_failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleResumeToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid token id")
		return
	}
	if err := s.Store.ResumeAPIToken(r.Context(), id); err != nil {
		writeTokenError(w, err, "resume_failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid token id")
		return
	}
	if err := s.Store.DeleteAPIToken(r.Context(), id); err != nil {
		writeTokenError(w, err, "delete_failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeTokenError(w http.ResponseWriter, err error, fallback string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "token_not_found", "token not found")
		return
	}
	writeError(w, http.StatusInternalServerError, fallback, err.Error())
}
