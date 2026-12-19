package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// CostEstimateRequest represents the JSON payload for POST /api/cost-estimates/calculate.
type CostEstimateRequest struct {
	Procedure string `json:"procedure"`
	RoomType  string `json:"room_type"` // "shared" or "single"
	Insurance string `json:"insurance"` // "standard", "preferential", or "uninsured"
}

// CostProcedure defines an indicative procedure entry in the cost catalog.
type CostProcedure struct {
	ID                  string  `json:"id"`
	Specialism          string  `json:"specialism"`
	SpecialismNL        string  `json:"-"`
	Name                string  `json:"name"`
	NameNL              string  `json:"-"`
	AvgStayDays         float64 `json:"avg_stay_days"`
	BaseSharedEUR       float64 `json:"-"`
	RoomSuppSingleEUR   float64 `json:"-"`
	HonSuppSingleEUR    float64 `json:"-"`
	UninsuredBaseEUR    float64 `json:"-"`
	PreferentialDiscPct float64 `json:"-"`
}

// CostEstimateResult is the itemized calculation returned by POST /api/cost-estimates/calculate.
type CostEstimateResult struct {
	Procedure               string  `json:"procedure"`
	Specialism              string  `json:"specialism"`
	AvgStayDays             float64 `json:"avg_stay_days"`
	RoomType                string  `json:"room_type"`
	Insurance               string  `json:"insurance"`
	PersonalShareEUR        float64 `json:"personal_share_eur"`
	RoomSupplementEUR       float64 `json:"room_supplement_eur"`
	HonorariumSupplementEUR float64 `json:"honorarium_supplement_eur"`
	TotalEstimateEUR        float64 `json:"total_estimate_eur"`
	Disclaimer              string  `json:"disclaimer"`
}

// JSONResponse is the structured response returned by cost-estimate endpoints.
type JSONResponse struct {
	OK       bool                `json:"ok"`
	Error    string              `json:"error,omitempty"`
	Estimate *CostEstimateResult `json:"estimate,omitempty"`
}

var procedureCatalog = []CostProcedure{
	{ID: "cataract", Specialism: "Ophthalmology", SpecialismNL: "Oftalmologie", Name: "Cataract", NameNL: "Cataract", AvgStayDays: 0.5, BaseSharedEUR: 145, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 280, UninsuredBaseEUR: 1150, PreferentialDiscPct: 0.35},
	{ID: "sterilisatie", Specialism: "Urology", SpecialismNL: "Urologie", Name: "Sterilization", NameNL: "Sterilisatie", AvgStayDays: 0.5, BaseSharedEUR: 95, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 190, UninsuredBaseEUR: 720, PreferentialDiscPct: 0.35},
	{ID: "besnijdenis", Specialism: "Urology", SpecialismNL: "Urologie", Name: "Circumcision", NameNL: "Besnijdenis", AvgStayDays: 0.5, BaseSharedEUR: 110, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 210, UninsuredBaseEUR: 850, PreferentialDiscPct: 0.35},
	{ID: "hysterectomie-vaginaal", Specialism: "Gynecology", SpecialismNL: "Gynaecologie", Name: "Vaginal Hysterectomy", NameNL: "Hysterectomie vaginaal", AvgStayDays: 3, BaseSharedEUR: 285, RoomSuppSingleEUR: 285, HonSuppSingleEUR: 680, UninsuredBaseEUR: 3400, PreferentialDiscPct: 0.40},
	{ID: "bevalling", Specialism: "Gynecology", SpecialismNL: "Gynaecologie", Name: "Childbirth", NameNL: "Bevalling", AvgStayDays: 3, BaseSharedEUR: 260, RoomSuppSingleEUR: 285, HonSuppSingleEUR: 520, UninsuredBaseEUR: 2950, PreferentialDiscPct: 0.40},
	{ID: "bevalling-epidurale", Specialism: "Gynecology", SpecialismNL: "Gynaecologie", Name: "Childbirth with Epidural", NameNL: "Bevalling met Epidurale", AvgStayDays: 3, BaseSharedEUR: 310, RoomSuppSingleEUR: 285, HonSuppSingleEUR: 640, UninsuredBaseEUR: 3350, PreferentialDiscPct: 0.40},
	{ID: "bevalling-keizersnede", Specialism: "Gynecology", SpecialismNL: "Gynaecologie", Name: "Cesarean Delivery", NameNL: "Bevalling met Keizersnede", AvgStayDays: 4, BaseSharedEUR: 390, RoomSuppSingleEUR: 380, HonSuppSingleEUR: 790, UninsuredBaseEUR: 4200, PreferentialDiscPct: 0.40},
	{ID: "baarmoedercurettage", Specialism: "Gynecology", SpecialismNL: "Gynaecologie", Name: "Uterine Curettage", NameNL: "Baarmoedercurettage", AvgStayDays: 0.5, BaseSharedEUR: 115, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 240, UninsuredBaseEUR: 980, PreferentialDiscPct: 0.35},
	{ID: "extractie-4-wijsheidstanden", Specialism: "Oral & Maxillofacial Surgery", SpecialismNL: "MKA", Name: "Extraction of 4 Wisdom Teeth", NameNL: "Extractie 4 wijsheidstanden", AvgStayDays: 0.5, BaseSharedEUR: 165, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 340, UninsuredBaseEUR: 1250, PreferentialDiscPct: 0.30},
	{ID: "resectie-varices", Specialism: "Vascular Surgery", SpecialismNL: "Vaatheelkunde", Name: "Bilateral Varicose Vein Resection", NameNL: "Volledige bil resectie varices", AvgStayDays: 1, BaseSharedEUR: 190, RoomSuppSingleEUR: 110, HonSuppSingleEUR: 390, UninsuredBaseEUR: 1680, PreferentialDiscPct: 0.35},
	{ID: "verwijderen-galblaas", Specialism: "General Surgery", SpecialismNL: "Algemene Heelkunde", Name: "Gallbladder Removal (Cholecystectomy)", NameNL: "Verwijderen Galblaas", AvgStayDays: 2, BaseSharedEUR: 245, RoomSuppSingleEUR: 190, HonSuppSingleEUR: 540, UninsuredBaseEUR: 2750, PreferentialDiscPct: 0.40},
	{ID: "gastric-bypass", Specialism: "General Surgery", SpecialismNL: "Algemene Heelkunde", Name: "Gastric Bypass", NameNL: "Gastric Bypass", AvgStayDays: 3, BaseSharedEUR: 980, RoomSuppSingleEUR: 285, HonSuppSingleEUR: 1150, UninsuredBaseEUR: 6400, PreferentialDiscPct: 0.25},
	{ID: "wegnemen-amandelen", Specialism: "ENT", SpecialismNL: "NKO", Name: "Tonsillectomy", NameNL: "Wegnemen Amandelen", AvgStayDays: 1, BaseSharedEUR: 135, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 260, UninsuredBaseEUR: 1120, PreferentialDiscPct: 0.40},
	{ID: "plaatsen-diabolos", Specialism: "ENT", SpecialismNL: "NKO", Name: "Ear Tube Insertion (Tympanostomy)", NameNL: "Plaatsen Diabolo's", AvgStayDays: 0.5, BaseSharedEUR: 85, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 175, UninsuredBaseEUR: 690, PreferentialDiscPct: 0.40},
	{ID: "totale-knieprothese", Specialism: "Orthopedics", SpecialismNL: "Orthopedie", Name: "Total Knee Replacement", NameNL: "Totale Knieprothese", AvgStayDays: 4, BaseSharedEUR: 590, RoomSuppSingleEUR: 380, HonSuppSingleEUR: 1250, UninsuredBaseEUR: 7800, PreferentialDiscPct: 0.35},
	{ID: "totale-heupprothese", Specialism: "Orthopedics", SpecialismNL: "Orthopedie", Name: "Total Hip Replacement", NameNL: "Totale Heupprothese", AvgStayDays: 4, BaseSharedEUR: 575, RoomSuppSingleEUR: 380, HonSuppSingleEUR: 1220, UninsuredBaseEUR: 7500, PreferentialDiscPct: 0.35},
	{ID: "carpal-tunnel", Specialism: "Orthopedics", SpecialismNL: "Orthopedie", Name: "Carpal Tunnel Release", NameNL: "Carpal Tunnel", AvgStayDays: 0.5, BaseSharedEUR: 95, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 220, UninsuredBaseEUR: 840, PreferentialDiscPct: 0.35},
	{ID: "meniscectomie", Specialism: "Orthopedics", SpecialismNL: "Orthopedie", Name: "Meniscectomy", NameNL: "Meniscectomie", AvgStayDays: 0.5, BaseSharedEUR: 155, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 340, UninsuredBaseEUR: 1480, PreferentialDiscPct: 0.35},
	{ID: "gastroscopie", Specialism: "Gastroenterology", SpecialismNL: "Gastro-enterologie", Name: "Gastroscopy", NameNL: "Gastroscopie", AvgStayDays: 0.5, BaseSharedEUR: 65, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 145, UninsuredBaseEUR: 480, PreferentialDiscPct: 0.45},
	{ID: "coloscopie", Specialism: "Gastroenterology", SpecialismNL: "Gastro-enterologie", Name: "Colonoscopy", NameNL: "Coloscopie", AvgStayDays: 0.5, BaseSharedEUR: 85, RoomSuppSingleEUR: 85, HonSuppSingleEUR: 195, UninsuredBaseEUR: 640, PreferentialDiscPct: 0.45},
	{ID: "plaatsen-pacemaker", Specialism: "Cardiology", SpecialismNL: "Cardiologie", Name: "Pacemaker Implantation", NameNL: "Plaatsen pacemaker", AvgStayDays: 2, BaseSharedEUR: 340, RoomSuppSingleEUR: 190, HonSuppSingleEUR: 720, UninsuredBaseEUR: 5200, PreferentialDiscPct: 0.40},
	{ID: "slaapkliniek", Specialism: "Pulmonology", SpecialismNL: "Pneumologie", Name: "Sleep Study (Polysomnography)", NameNL: "Slaapkliniek (polysomnografie)", AvgStayDays: 1, BaseSharedEUR: 120, RoomSuppSingleEUR: 95, HonSuppSingleEUR: 185, UninsuredBaseEUR: 920, PreferentialDiscPct: 0.40},
	{ID: "nmr-lidmaat", Specialism: "Medical Imaging", SpecialismNL: "Medische Beeldvorming", Name: "MRI Limb", NameNL: "NMR lidmaat", AvgStayDays: 0, BaseSharedEUR: 42, RoomSuppSingleEUR: 0, HonSuppSingleEUR: 0, UninsuredBaseEUR: 260, PreferentialDiscPct: 0.55},
	{ID: "nmr-hoofd", Specialism: "Medical Imaging", SpecialismNL: "Medische Beeldvorming", Name: "MRI Brain / Head", NameNL: "NMR hoofd", AvgStayDays: 0, BaseSharedEUR: 45, RoomSuppSingleEUR: 0, HonSuppSingleEUR: 0, UninsuredBaseEUR: 280, PreferentialDiscPct: 0.55},
	{ID: "ct-thorax", Specialism: "Medical Imaging", SpecialismNL: "Medische Beeldvorming", Name: "CT Scan Thorax", NameNL: "CT-scan Thorax", AvgStayDays: 0, BaseSharedEUR: 38, RoomSuppSingleEUR: 0, HonSuppSingleEUR: 0, UninsuredBaseEUR: 230, PreferentialDiscPct: 0.55},
	{ID: "ct-abdomen", Specialism: "Medical Imaging", SpecialismNL: "Medische Beeldvorming", Name: "CT Scan Abdomen", NameNL: "CT-scan Abdomen", AvgStayDays: 0, BaseSharedEUR: 42, RoomSuppSingleEUR: 0, HonSuppSingleEUR: 0, UninsuredBaseEUR: 250, PreferentialDiscPct: 0.55},
}

type rateLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	limit   int
	clients map[string][]time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		window:  window,
		limit:   limit,
		clients: make(map[string][]time.Time),
	}
}

func (rl *rateLimiter) allow(ip string, now time.Time) bool {
	if rl == nil {
		return true
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()

	cutoff := now.Add(-rl.window)
	if len(rl.clients) >= 10000 {
		for k, list := range rl.clients {
			keptK := list[:0]
			for _, ts := range list {
				if ts.After(cutoff) {
					keptK = append(keptK, ts)
				}
			}
			if len(keptK) == 0 {
				delete(rl.clients, k)
			} else {
				rl.clients[k] = keptK
			}
		}
	}

	timestamps := rl.clients[ip]
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= rl.limit {
		if len(kept) == 0 {
			delete(rl.clients, ip)
		} else {
			rl.clients[ip] = kept
		}
		return false
	}
	kept = append(kept, now)
	rl.clients[ip] = kept
	return true
}

func clientIP(r *http.Request) string {
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSpace(h)
	}
	return host
}

func requestLang(r *http.Request) string {
	raw := strings.TrimSpace(r.URL.Query().Get("lang"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("Accept-Language"))
	}
	if raw != "" {
		if idx := strings.IndexAny(raw, ",;"); idx >= 0 {
			raw = raw[:idx]
		}
		raw = strings.ToLower(strings.TrimSpace(raw))
		if raw == "nl" || strings.HasPrefix(raw, "nl-") {
			return "nl"
		}
	}
	return "en"
}

func localizeMsg(lang, en, nl string) string {
	if lang == "nl" {
		return nl
	}
	return en
}

func localizeProcedure(p CostProcedure, lang string) CostProcedure {
	out := p
	if lang == "nl" {
		if p.SpecialismNL != "" {
			out.Specialism = p.SpecialismNL
		}
		if p.NameNL != "" {
			out.Name = p.NameNL
		}
	}
	return out
}

func localizedProcedures(lang string) []CostProcedure {
	out := make([]CostProcedure, len(procedureCatalog))
	for i, p := range procedureCatalog {
		out[i] = localizeProcedure(p, lang)
	}
	return out
}

func roundEUR(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, JSONResponse{
				OK:    false,
				Error: "Content-Type must be application/json.",
			})
			return false
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	defer r.Body.Close()

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, JSONResponse{
				OK:    false,
				Error: "Request payload too large.",
			})
			return false
		}
		writeJSON(w, http.StatusBadRequest, JSONResponse{
			OK:    false,
			Error: "Invalid JSON payload.",
		})
		return false
	}
	return true
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(allowedOrigin string, next http.Handler) http.Handler {
	allowedOrigin = strings.TrimRight(strings.TrimSpace(allowedOrigin), "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowedOrigin != "" && origin == allowedOrigin {
			w.Header().Set("Access-Control-Allow-Origin", allowedOrigin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept-Language")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func newMux(limiter *rateLimiter) *http.ServeMux {
	if limiter == nil {
		limiter = newRateLimiter(30, time.Minute)
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/cost-estimates/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("GET /api/cost-estimates", func(w http.ResponseWriter, r *http.Request) {
		lang := requestLang(r)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"procedures": localizedProcedures(lang),
			"room_types": []string{"shared", "single"},
			"insurances": []string{"standard", "preferential", "uninsured"},
		})
	})

	mux.HandleFunc("POST /api/cost-estimates/calculate", func(w http.ResponseWriter, r *http.Request) {
		lang := requestLang(r)
		if !limiter.allow(clientIP(r), time.Now()) {
			writeJSON(w, http.StatusTooManyRequests, JSONResponse{
				OK:    false,
				Error: localizeMsg(lang, "Too many requests. Please wait a minute before trying again.", "Te veel verzoeken. Wacht even voordat u het opnieuw probeert."),
			})
			return
		}
		var req CostEstimateRequest
		if !decodeStrictJSON(w, r, &req) {
			return
		}

		procKey := strings.ToLower(strings.TrimSpace(req.Procedure))
		var found *CostProcedure
		for i := range procedureCatalog {
			p := &procedureCatalog[i]
			if p.ID == procKey || strings.ToLower(p.Name) == procKey || strings.ToLower(p.NameNL) == procKey {
				found = p
				break
			}
		}
		if found == nil {
			writeJSON(w, http.StatusBadRequest, JSONResponse{
				OK:    false,
				Error: localizeMsg(lang, "Unknown procedure selected.", "Onbekende ingreep geselecteerd."),
			})
			return
		}

		room := strings.ToLower(strings.TrimSpace(req.RoomType))
		if room == "" {
			room = "shared"
		}
		if room != "shared" && room != "single" {
			writeJSON(w, http.StatusBadRequest, JSONResponse{
				OK:    false,
				Error: localizeMsg(lang, "Invalid room choice (select 'shared' or 'single').", "Ongeldige kamerkeuze (kies 'shared' of 'single')."),
			})
			return
		}

		ins := strings.ToLower(strings.TrimSpace(req.Insurance))
		if ins == "" {
			ins = "standard"
		}
		if ins != "standard" && ins != "preferential" && ins != "uninsured" {
			writeJSON(w, http.StatusBadRequest, JSONResponse{
				OK:    false,
				Error: localizeMsg(lang, "Invalid insurance coverage (select 'standard', 'preferential', or 'uninsured').", "Ongeldige verzekerbaarheid (kies 'standard', 'preferential' of 'uninsured')."),
			})
			return
		}

		var personalShare, roomSupp, honSupp float64
		switch ins {
		case "uninsured":
			personalShare = found.UninsuredBaseEUR
		case "preferential":
			personalShare = found.BaseSharedEUR * (1 - found.PreferentialDiscPct)
		default:
			personalShare = found.BaseSharedEUR
		}
		if room == "single" {
			roomSupp = found.RoomSuppSingleEUR
			honSupp = found.HonSuppSingleEUR
		}

		personalShare = roundEUR(personalShare)
		roomSupp = roundEUR(roomSupp)
		honSupp = roundEUR(honSupp)
		total := roundEUR(personalShare + roomSupp + honSupp)
		loc := localizeProcedure(*found, lang)

		writeJSON(w, http.StatusOK, JSONResponse{
			OK: true,
			Estimate: &CostEstimateResult{
				Procedure:               loc.Name,
				Specialism:              loc.Specialism,
				AvgStayDays:             found.AvgStayDays,
				RoomType:                room,
				Insurance:               ins,
				PersonalShareEUR:        personalShare,
				RoomSupplementEUR:       roomSupp,
				HonorariumSupplementEUR: honSupp,
				TotalEstimateEUR:        total,
				Disclaimer: localizeMsg(
					lang,
					"This is a non-binding estimate based on average length of stay. The final invoice may differ in case of complications, additional tests, or medication.",
					"Dit is een niet-bindende raming op basis van de gemiddelde verblijfsduur. De uiteindelijke factuur kan afwijken bij complicaties, extra onderzoeken of bijkomende medicatie.",
				),
			},
		})
	})

	return mux
}

func main() {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8082"
	}
	addr := strings.TrimSpace(os.Getenv("HOST")) + ":" + port
	allowedOrigin := os.Getenv("CORS_ALLOWED_ORIGIN")

	srv := &http.Server{
		Addr:              addr,
		Handler:           securityHeadersMiddleware(corsMiddleware(allowedOrigin, newMux(newRateLimiter(30, time.Minute)))),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("buddha-cms-example-api listening on %s", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
