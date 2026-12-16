package gatherings

// This file serves the gathering's 測試數據 page: the one place that holds
// the tools generating demo data for a gathering — random guests and
// random prize tiers. The generators draw names in the browser and post
// them one by one to the existing create endpoints (/api/gatherings/{id}/guests,
// /gatherings/{id}/prizes), so
// check-in credentials and prize positions keep being produced by the
// server exactly as they are for a hand-entered record; the page stores
// nothing of its own.

import (
	"net/http"

	"gatherings/internal/web"
)

// registerTestDataRoutes mounts the test-data page route on mux. It nests
// under /gatherings/{id} like the other gathering pages.
func (h *Handler) registerTestDataRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/testdata", h.testData)
}

// testData renders the page listing the gathering's test-data generators.
func (h *Handler) testData(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	h.render.Render(w, http.StatusOK, "testdata", web.TestDataView{
		Nav:       h.navGathering(acc, g, "testdata"),
		Gathering: *g,
	})
}
