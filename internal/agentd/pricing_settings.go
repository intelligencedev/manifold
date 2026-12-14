package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"manifold/internal/desktopauth"
	"manifold/internal/observability"
	"net/http"
)

type pricingStatus struct {
	Revision uint64                    `json:"revision"`
	Rules    []observability.PriceRule `json:"rules"`
}

func (a *app) pricingSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	d := a.desktopSettings
	target, ok := a.recorder.(interface {
		SetPrices(*observability.PriceBook)
	})
	if !a.singleUser || d == nil || !ok || !desktopauth.Verified(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "Desktop access required", http.StatusForbidden)
		return
	}
	var input struct {
		Revision *uint64                   `json:"revision"`
		Rules    []observability.PriceRule `json:"rules"`
	}
	var prices *observability.PriceBook
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || input.Revision == nil || input.Rules == nil {
			writeError(w, 400, errSetupInvalid)
			return
		}
		var err error
		prices, err = observability.CompilePrices(input.Rules)
		if err != nil {
			writeError(w, 400, errSetupInvalid)
			return
		}
	default:
		w.Header().Set("Allow", "GET, PUT")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a.settingsMu.Lock()
	defer a.settingsMu.Unlock()
	if input.Revision != nil {
		err := d.commitPreferences(*input.Revision, func(doc *settingsDocument) { doc.Prices = input.Rules })
		if errors.Is(err, errStaleRevision) {
			writeError(w, 409, errStaleRevision)
			return
		}
		if err != nil {
			writeError(w, 500, errors.New("Could not save rates. Check storage and retry."))
			return
		}
		target.SetPrices(prices)
	}
	rules := d.current.Prices
	if rules == nil {
		rules = []observability.PriceRule{}
	}
	writeJSON(w, 200, pricingStatus{Revision: d.current.Revision, Rules: rules})
}
