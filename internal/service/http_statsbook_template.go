package service

import "net/http"

func (a apiRouter) registerStatsbookTemplateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/statsbook-template", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		configured, err := a.s.HasStatsbookTemplate(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]any{"configured": configured, "max_bytes": MaxStatsbookTemplateBytes}, err)
	}))
	mux.HandleFunc("PUT /api/auth/statsbook-template", a.hnso(a.uploadStatsbookTemplate))
	mux.HandleFunc("DELETE /api/auth/statsbook-template", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		err := a.s.DeleteStatsbookTemplate(r.Context(), sess)
		respond(w, r, http.StatusOK, map[string]bool{"configured": false}, err)
	}))
}

func (a apiRouter) uploadStatsbookTemplate(w http.ResponseWriter, r *http.Request, sess Session) {
	w.Header().Set(headerCacheControl, cacheNoStore)
	if a.cfg.ValidateStatsbookTemplate == nil {
		writeError(w, r, ErrUnavailable)
		return
	}
	var in struct {
		Workbook []byte `json:"workbook"`
	}
	const bodyLimit = 4*((MaxStatsbookTemplateBytes+2)/3) + 1024
	if !decodeLimited(w, r, &in, bodyLimit, "StatsBook workbook must be 1 MiB or smaller") {
		return
	}
	if len(in.Workbook) == 0 || len(in.Workbook) > MaxStatsbookTemplateBytes {
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "INVALID_STATSBOOK_TEMPLATE", Message: "Choose a blank StatsBook workbook no larger than 1 MiB."})
		return
	}
	if err := a.cfg.ValidateStatsbookTemplate(in.Workbook); err != nil {
		writeJSON(w, r, http.StatusBadRequest, errorBody{Error: "INVALID_STATSBOOK_TEMPLATE", Message: err.Error()})
		return
	}
	err := a.s.SaveStatsbookTemplate(r.Context(), sess, in.Workbook)
	respond(w, r, http.StatusOK, map[string]bool{"configured": true}, err)
}
