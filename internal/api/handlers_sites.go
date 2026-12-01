package api

import (
	"errors"
	"net/http"
	"strings"

	"docompose/internal/site"
	"docompose/internal/store"
)

type siteView struct {
	store.Site
	PrimaryDomain string   `json:"primary_domain"`
	RootDomain    string   `json:"root_domain,omitempty"`
	Aliases       []string `json:"aliases"`
}

type siteInput struct {
	Name           string                `json:"name"`
	Kind           string                `json:"kind"`
	UpstreamType   string                `json:"upstream_type"`
	Upstream       string                `json:"upstream"`
	StackID        *int64                `json:"stack_id"`
	ServiceName    string                `json:"service_name"`
	ServicePort    int                   `json:"service_port"`
	Options        store.SiteOptions     `json:"options"`
	Enabled        *bool                 `json:"enabled"`
	Primary        string                `json:"primary_domain"`
	Aliases        []string              `json:"aliases"`
	BasicAuthUsers []site.BasicAuthInput `json:"basic_auth_users"`
}

func toSiteView(s store.Site) siteView {
	v := siteView{Site: s, Aliases: []string{}}
	v.OptionsData.BasicAuth = sanitizeBasicAuth(s.OptionsData.BasicAuth)
	for _, d := range s.Domains {
		if d.IsPrimary {
			v.PrimaryDomain = d.Domain
			if s.Kind == "wildcard" {
				v.RootDomain = strings.TrimPrefix(d.Domain, "*.")
			}
		} else {
			v.Aliases = append(v.Aliases, d.Domain)
		}
	}
	return v
}

func (s *Server) handleListSites(w http.ResponseWriter, r *http.Request) {
	sites, err := s.Sites.List(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list_sites_failed", err.Error())
		return
	}
	out := make([]siteView, 0, len(sites))
	for _, v := range sites {
		out = append(out, toSiteView(v))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sites": out})
}

func (s *Server) handleGetSite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid site id")
		return
	}
	site, err := s.Sites.Get(r.Context(), id)
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": toSiteView(*site)})
}

func (s *Server) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in siteInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	site, err := s.Sites.Create(r.Context(), site.Input{
		Name: in.Name, Kind: in.Kind, UpstreamType: in.UpstreamType, Upstream: in.Upstream,
		StackID: in.StackID, ServiceName: in.ServiceName, ServicePort: in.ServicePort, Options: in.Options,
		Enabled: enabled, Primary: in.Primary, Aliases: in.Aliases, BasicAuthUsers: in.BasicAuthUsers,
	})
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"site": toSiteView(*site)})
}

func (s *Server) handleUpdateSite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid site id")
		return
	}
	var in siteInput
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	site, err := s.Sites.Update(r.Context(), id, site.Input{
		Name: in.Name, Kind: in.Kind, UpstreamType: in.UpstreamType, Upstream: in.Upstream,
		StackID: in.StackID, ServiceName: in.ServiceName, ServicePort: in.ServicePort, Options: in.Options,
		Enabled: enabled, Primary: in.Primary, Aliases: in.Aliases, BasicAuthUsers: in.BasicAuthUsers,
	})
	if err != nil {
		writeSiteError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"site": toSiteView(*site)})
}

func (s *Server) handleDeleteSite(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid site id")
		return
	}
	if err := s.Sites.Delete(r.Context(), id); err != nil {
		writeSiteError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReorderSites(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var in struct {
		IDs []int64 `json:"ids"`
	}
	if err := decodeJSON(w, r, &in); err != nil {
		return
	}
	if err := s.Sites.Reorder(r.Context(), in.IDs); err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeError(w, http.StatusConflict, "order_conflict", "order does not match current site set")
			return
		}
		writeError(w, http.StatusInternalServerError, "reorder_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func sanitizeBasicAuth(users []store.BasicAuthUser) []store.BasicAuthUser {
	out := make([]store.BasicAuthUser, 0, len(users))
	for _, u := range users {
		out = append(out, store.BasicAuthUser{Username: u.Username})
	}
	return out
}

func writeSiteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "site_not_found", "site not found")
	case errors.Is(err, site.ErrValidation):
		writeError(w, http.StatusBadRequest, "validation", err.Error())
	case errors.Is(err, site.ErrConflict), errors.Is(err, store.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "site_failed", err.Error())
	}
}
