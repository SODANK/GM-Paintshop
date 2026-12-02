package esp

// The Paintshop module's admin page: the master switch, the three fees, the paint jobs (with
// Clear) and how many stations offer the service. Core declares the seams (esp.go); this file
// fills them. The game server half sets the hooks below at boot (main/paintshop_boot.go).

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	evedb "gurimoon/db"
)

// PaintshopClearHook deletes a ship's paint job and shows anyone in range its stock look. Set by
// the game server at boot; nil until then.
var PaintshopClearHook func(itemID int64) error

// PaintshopReady reports whether the game server finished the Paintshop's boot. nil until set.
var PaintshopReady func() bool

func init() {
	ModulePages["paintshop.html"] = paintshopAdminTmpl
	ModuleNav = append(ModuleNav, ModuleNavSection{Title: "Paintshop",
		Links: []ModuleNavLink{{Label: "Paint jobs", Path: "/paintshop", Page: "paintshop"}}})
	moduleServerRoutes = append(moduleServerRoutes, func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("/paintshop", s.authMiddleware(s.handlePaintshop))
	})
}

type paintshopJobView struct {
	evedb.PaintshopJobRow
	When string
}

func (s *Server) handlePaintshop(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if r.Method == http.MethodPost {
		s.handlePaintshopAction(w, r, ctx)
		return
	}
	rows, err := evedb.ListPaintshopJobs(ctx, s.db, 500)
	if err != nil {
		s.render(w, "error.html", map[string]any{"Error": "Paintshop table is not ready: " + err.Error(), "Page": "paintshop"})
		return
	}
	jobs := make([]paintshopJobView, 0, len(rows))
	for _, j := range rows {
		jobs = append(jobs, paintshopJobView{PaintshopJobRow: j, When: time.Unix(j.Updated, 0).UTC().Format("2006-01-02 15:04")})
	}
	flagged, total, err := evedb.CountPaintshopStations(ctx, s.db)
	if err != nil {
		flagged, total = -1, -1
	}
	enabled := true
	if v, ok := evedb.CachedSetting("paintshop.enabled"); ok && strings.TrimSpace(v) == "0" {
		enabled = false
	}
	ready := PaintshopReady != nil && PaintshopReady()
	s.render(w, "paintshop.html", map[string]any{
		"Page":         "paintshop",
		"Msg":          r.URL.Query().Get("msg"),
		"Ready":        ready,
		"Enabled":      enabled,
		"FeeLivery":    evedb.CachedSettingFloat("paintshop.feeLivery", 500000, 0, 1e12),
		"FeePrimary":   evedb.CachedSettingFloat("paintshop.feePrimary", 150000, 0, 1e12),
		"FeeSecondary": evedb.CachedSettingFloat("paintshop.feeSecondary", 150000, 0, 1e12),
		"FeeEmblem":    evedb.CachedSettingFloat("paintshop.feeEmblem", 250000, 0, 1e12),
		"Jobs":         jobs,
		"Flagged":      flagged,
		"Stations":     total,
	})
}

func (s *Server) handlePaintshopAction(w http.ResponseWriter, r *http.Request, ctx context.Context) {
	back := func(msg string) {
		http.Redirect(w, r, "/paintshop?msg="+url.QueryEscape(msg), http.StatusSeeOther)
	}
	if err := r.ParseForm(); err != nil {
		back("Bad form: " + err.Error())
		return
	}
	switch r.FormValue("action") {
	case "settings":
		enabled := "0"
		if r.FormValue("enabled") != "" {
			enabled = "1"
		}
		vals := map[string]string{"paintshop.enabled": enabled}
		for _, f := range []string{"feeLivery", "feePrimary", "feeSecondary", "feeEmblem"} {
			v, err := strconv.ParseFloat(strings.TrimSpace(strings.ReplaceAll(r.FormValue(f), ",", "")), 64)
			if err != nil || v < 0 || v > 1e12 {
				back("Fees are ISK amounts from 0 to 1,000,000,000,000.")
				return
			}
			vals["paintshop."+f] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if err := evedb.EnsureServerSettingsTable(ctx, s.db); err != nil {
			back("Settings table: " + err.Error())
			return
		}
		for k, v := range vals {
			if err := evedb.SetServerSetting(ctx, s.db, k, v); err != nil {
				back("Saving " + k + ": " + err.Error())
				return
			}
		}
		back("Paintshop settings saved.")
	case "clear":
		id, err := strconv.ParseInt(r.FormValue("itemID"), 10, 64)
		if err != nil || id <= 0 {
			back("Bad ship ID.")
			return
		}
		if PaintshopClearHook == nil {
			back("The game server's Paintshop is not running; nothing was cleared.")
			return
		}
		if err := PaintshopClearHook(id); err != nil {
			back("Clearing ship " + strconv.FormatInt(id, 10) + ": " + err.Error())
			return
		}
		back("Ship " + strconv.FormatInt(id, 10) + " is back to stock.")
	default:
		back("Unknown action.")
	}
}
