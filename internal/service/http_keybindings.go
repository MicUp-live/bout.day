package service

import "net/http"

func (a apiRouter) registerKeybindingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/keybindings", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		view, err := a.s.Keybindings(r.Context(), sess)
		respond(w, r, http.StatusOK, view, err)
	}))
	mux.HandleFunc("PUT /api/auth/keybindings", a.hnso(func(w http.ResponseWriter, r *http.Request, sess Session) {
		w.Header().Set(headerCacheControl, cacheNoStore)
		var bindings map[string]string
		if !decodeLimited(w, r, &bindings, MaxKeybindingsBytes, "keyboard shortcuts must be 4 KiB or smaller") {
			return
		}
		view, err := a.s.SaveKeybindings(r.Context(), sess, bindings)
		respond(w, r, http.StatusOK, view, err)
	}))
}
