package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"docompose/internal/certjob"
	"docompose/internal/store"
)

type certJobView struct {
	store.CertificateJob
	CredentialsConfigured bool `json:"credentials_configured"`
}

func (s *Server) handleListCertJobs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	jobs, err := s.Store.ListCertificateJobs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_cert_jobs_failed", err.Error())
		return
	}
	out := make([]certJobView, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, certJobView{CertificateJob: j, CredentialsConfigured: j.CredentialsEnc != ""})
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out})
}

func (s *Server) handleCreateCertJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in certjob.Input
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	j, err := s.CertJobs.Create(r.Context(), in)
	if err != nil {
		writeCertJobError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"job": certJobView{CertificateJob: *j, CredentialsConfigured: j.CredentialsEnc != ""}})
}

func (s *Server) handleUpdateCertJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid job id")
		return
	}
	var in certjob.Input
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	j, err := s.CertJobs.Update(r.Context(), id, in)
	if err != nil {
		writeCertJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": certJobView{CertificateJob: *j, CredentialsConfigured: j.CredentialsEnc != ""}})
}

func (s *Server) handleDeleteCertJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid job id")
		return
	}
	if err := s.Store.DeleteCertificateJob(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cert_job_not_found", "job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "delete_cert_job_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunCertJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid job id")
		return
	}
	if _, err := s.Store.GetCertificateJob(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "cert_job_not_found", "job not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "cert_job_failed", err.Error())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		if err := s.CertJobs.Run(ctx, id); err != nil && s.Logger != nil {
			s.Logger.Warn("certificate job failed", "id", id, "error", err)
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

func writeCertJobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "cert_job_not_found", "job not found")
	case errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "cert_job_conflict", err.Error())
	case errors.Is(err, certjob.ErrValidation):
		writeError(w, http.StatusBadRequest, "validation", err.Error())
	case errors.Is(err, certjob.ErrDocker):
		writeError(w, http.StatusNotImplemented, "engine_unavailable", "Docker is unavailable")
	default:
		writeError(w, http.StatusInternalServerError, "cert_job_failed", err.Error())
	}
}
