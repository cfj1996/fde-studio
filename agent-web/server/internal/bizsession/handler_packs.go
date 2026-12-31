package bizsession

import "net/http"

func (h *Handler) handleListPacks(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	pl, ok := h.client.(PackLister)
	if !ok || pl == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "pack list proxy is not configured on runtime client")
		return
	}
	packs, err := pl.ListPacks(r.Context(), caller.HubToken)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if packs == nil {
		packs = []AccessiblePackItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"packs": packs})
}
