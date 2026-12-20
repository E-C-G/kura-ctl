package web

// État des postes lu chez healthchecks (EVO-05, lot 1).
//
// La clé API en lecture seule du projet healthchecks est chiffrée avec la clé
// d'administration Wasabi, dans le trousseau, derrière le mot de passe maître : elle
// ne vit en mémoire que console déverrouillée, et les relevés n'ont lieu qu'alors. La
// base ne garde que l'adresse de l'API, le unique_key du check de chaque poste et le
// dernier état relevé.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/E-C-G/kura-ctl/internal/healthchecks"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// hcSession : relevés healthchecks d'une session déverrouillée.
type hcSession struct {
	mu      sync.Mutex
	key     string               // clé API en lecture seule ; "" : non réglée
	checks  []healthchecks.Check // checks du dernier relevé réussi
	blocked bool                 // un relevé a vu une clé en lecture et écriture : relevés arrêtés
	kick    chan struct{}        // relevé immédiat
	polling sync.Mutex           // un relevé à la fois
	flipsAt time.Time            // dernier relevé réussi des changements d'état
}

func (h *hcSession) snapshot() (key string, checks []healthchecks.Check, blocked bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.key, h.checks, h.blocked
}

func (h *hcSession) setKey(key string, checks []healthchecks.Check) {
	h.mu.Lock()
	h.key, h.checks, h.blocked = key, checks, false
	h.mu.Unlock()
	h.wake()
}

func (h *hcSession) wake() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}

func (s *Server) hcBase(ctx context.Context) string {
	return jobs.LoadHCStatus(ctx, s.Store).Base
}

func (s *Server) hcClient(ctx context.Context, key string) *healthchecks.Client {
	return &healthchecks.Client{Base: s.hcBase(ctx), Key: key, HTTP: s.HCClient}
}

// hcPoll relève l'état des checks maintenant (rien sans clé, ou après une clé vue en
// lecture et écriture).
func (s *Server) hcPoll(o *unlocked) error {
	o.hc.polling.Lock()
	defer o.hc.polling.Unlock()
	key, _, blocked := o.hc.snapshot()
	if key == "" || blocked {
		return nil
	}
	ctx, cancel := context.WithTimeout(o.ctx, time.Minute)
	defer cancel()
	res, err := jobs.PollHC(ctx, s.Store, s.hcClient(ctx, key), s.now())
	switch {
	case errors.Is(err, healthchecks.ErrReadWrite):
		o.hc.mu.Lock()
		if o.hc.key == key {
			o.hc.blocked = true
		}
		o.hc.mu.Unlock()
		_ = s.Store.Audit(context.Background(), "relevé healthchecks", "console", store.ResultError,
			"la clé donne les URL de ping : relevés arrêtés, régler une clé en lecture seule")
		s.Log.Warn("healthchecks : clé en lecture et écriture, relevés arrêtés")
		return err
	case err != nil:
		if o.ctx.Err() == nil {
			s.Log.Warn("healthchecks : relevé", "err", err)
		}
		return err
	}
	o.hc.mu.Lock()
	if o.hc.key == key {
		o.hc.checks = res.Checks
	}
	due := s.now().Sub(o.hc.flipsAt) >= jobs.HCFlipsEvery || len(res.Linked) > 0
	o.hc.mu.Unlock()
	// Changements d'état : une fois par heure (un appel par check lié), et tout de
	// suite après un lien.
	if due {
		if _, err := jobs.PollHCFlips(ctx, s.Store, s.hcClient(ctx, key)); err != nil {
			if o.ctx.Err() == nil {
				s.Log.Warn("healthchecks : changements d'état", "err", err)
			}
			return nil
		}
		o.hc.mu.Lock()
		o.hc.flipsAt = s.now()
		o.hc.mu.Unlock()
	}
	return nil
}

// hcFlipsNow : prochain relevé avec les changements d'état (après un lien manuel).
func (h *hcSession) flipsNow() {
	h.mu.Lock()
	h.flipsAt = time.Time{}
	h.mu.Unlock()
}

// hcLoop relève tout de suite, puis toutes les 10 minutes ou à la demande, tant que
// la session est ouverte.
func (s *Server) hcLoop(o *unlocked) {
	every := s.HCEvery
	if every <= 0 {
		every = healthchecks.Every
	}
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-o.ctx.Done():
			return
		case <-t.C:
		case <-o.hc.kick:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
		}
		_ = s.hcPoll(o)
		t.Reset(every)
	}
}

// --- affichage ----------------------------------------------------------------

// hcCell : état de la dernière sauvegarde d'un poste, prêt à afficher.
type hcCell struct {
	jobs.HCPoste
	Label  string
	Class  string // classes du badge
	Detail string
}

func hcCellOf(p jobs.HCPoste) hcCell {
	c := hcCell{HCPoste: p}
	st := p.State
	lastPing := "aucun signal reçu"
	if !st.LastPing.IsZero() {
		lastPing = "dernier signal le " + dateTimeFR(st.LastPing)
	}
	switch p.Kind {
	case jobs.HCOK:
		c.Label, c.Class, c.Detail = "OK", "badge ok", lastPing
	case jobs.HCGrace:
		c.Label, c.Class = "En retard", "badge sev-moyenne"
		c.Detail = lastPing
		if !st.NextPing.IsZero() {
			c.Detail = "attendue le " + dateTimeFR(st.NextPing) + ", " + lastPing
		}
	case jobs.HCDown:
		c.Label, c.Class, c.Detail = "Échec ou absente", "badge sev-critique", lastPing
	case jobs.HCPaused:
		c.Label, c.Class, c.Detail = "En pause", "badge muted", lastPing
	case jobs.HCNew:
		c.Label, c.Class, c.Detail = "Nouveau", "badge muted", "aucun signal reçu depuis la création du check"
	case jobs.HCMissing:
		c.Label, c.Class, c.Detail = "Check introuvable", "badge sev-moyenne", "le check lié n'est plus dans le projet healthchecks"
	case jobs.HCUnread:
		c.Label, c.Class, c.Detail = "Pas encore relevé", "badge muted", "check lié, état au prochain relevé"
	default:
		c.Label, c.Class = "Non suivi", "badge muted"
		switch {
		case p.Webhook:
			c.Detail = "bilan envoyé par webhook"
		case p.Link.UniqueKey == "" && p.Link.How == store.HCUnlinked:
			c.Detail = "délié à la main"
		case p.Link.UniqueKey == "":
			c.Detail = "aucun check lié"
		default:
			c.Detail = "healthchecks non réglé"
		}
	}
	if st.Started && (p.Kind == jobs.HCOK || p.Kind == jobs.HCGrace || p.Kind == jobs.HCDown) {
		c.Detail += " · sauvegarde en cours"
	}
	return c
}

// hcHeader : ce qu'affichent la vue d'ensemble et la page du poste en tête.
type hcHeader struct {
	Configured bool
	Status     jobs.HCStatus
	Stale      bool // aucun relevé réussi depuis plus d'une heure
	Blocked    bool // clé vue en lecture et écriture
	Faults     int  // postes en défaut
}

func (s *Server) hcHeaderFor(ctx context.Context) (hcHeader, string, []healthchecks.Check) {
	h := hcHeader{Status: jobs.LoadHCStatus(ctx, s.Store)}
	var key string
	var checks []healthchecks.Check
	if o := s.current(); o != nil {
		key, checks, h.Blocked = o.hc.snapshot()
	}
	h.Configured = key != ""
	h.Stale = h.Configured && h.Status.Stale(s.now())
	return h, key, checks
}

// hcCells renvoie l'état de chaque poste suivi, par bucket.
func (s *Server) hcCells(ctx context.Context, buckets []store.Bucket, configured bool) map[string]hcCell {
	postes, err := jobs.HCPostes(ctx, s.Store, buckets, configured)
	if err != nil {
		s.Log.Warn("healthchecks : état des postes", "err", err)
	}
	out := map[string]hcCell{}
	for _, b := range buckets {
		p, ok := postes[b.Name]
		if !ok {
			p = jobs.HCPoste{Kind: jobs.HCUntracked}
		}
		out[b.Name] = hcCellOf(p)
	}
	return out
}

// bucketRow : ligne de la vue d'ensemble.
type bucketRow struct {
	jobs.BucketSummary
	HC hcCell
}

func (s *Server) overviewRows(ctx context.Context, ov jobs.Overview) ([]bucketRow, hcHeader) {
	h, _, _ := s.hcHeaderFor(ctx)
	bs := make([]store.Bucket, len(ov.Buckets))
	for i, b := range ov.Buckets {
		bs[i] = b.Bucket
	}
	cells := s.hcCells(ctx, bs, h.Configured)
	rows := make([]bucketRow, len(ov.Buckets))
	for i, b := range ov.Buckets {
		rows[i] = bucketRow{BucketSummary: b, HC: cells[b.Name]}
		if rows[i].HC.Fault() {
			h.Faults++
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].HC.Rank() < rows[j].HC.Rank() })
	return rows, h
}

// hcChoice : check proposé au lien sur la page du poste.
type hcChoice struct {
	UniqueKey string
	Label     string
	Tags      string
	Suggested bool // porte le nom du bucket
}

// hcPanel : section « Dernière sauvegarde » de la page du poste.
type hcPanel struct {
	hcHeader
	Cell    hcCell
	Choices []hcChoice
	Period  string
	Band    []hcBandCell // 90 derniers jours, le plus ancien d'abord
	BandOK  int          // jours avec un succès dans la bande
	Flips   []hcFlipRow  // derniers changements d'état
}

// hcBandCell : un carré de la bande des jours.
type hcBandCell struct {
	jobs.HCBandDay
	Title string
}

// hcFlipRow : un changement d'état affiché.
type hcFlipRow struct {
	At    time.Time
	Up    bool
	Since string // durée de l'état précédent
}

// BandDays : profondeur de la bande sur la page du poste.
const BandDays = 90

var bandLabels = map[string]string{jobs.DayOK: "succès", jobs.DayFail: "échec", jobs.DayNone: "rien reçu",
	jobs.DayUnread: "non relevé (console fermée)", jobs.DayBefore: "avant le suivi"}

func (s *Server) hcPanelFor(ctx context.Context, b store.Bucket) hcPanel {
	h, _, checks := s.hcHeaderFor(ctx)
	p := hcPanel{hcHeader: h, Cell: s.hcCells(ctx, []store.Bucket{b}, h.Configured)[b.Name]}
	st := p.Cell.State
	switch {
	case st.Schedule != "":
		p.Period = "planning « " + st.Schedule + " »"
		if st.TZ != "" {
			p.Period += " (" + st.TZ + ")"
		}
	case st.Timeout > 0:
		p.Period = "période " + duration(st.Timeout)
	}
	if st.Grace > 0 && p.Period != "" {
		p.Period += ", délai de grâce " + duration(st.Grace)
	}
	if p.Cell.Link.UniqueKey != "" {
		if band, err := jobs.HCBand(ctx, s.Store, b.Name, p.Cell.Link.LinkedAt, s.now(), BandDays); err == nil {
			for _, d := range band {
				t, _ := time.ParseInLocation("2006-01-02 15:04", d.Day+" 12:00", jobs.Paris) // midi : même jour partout
				p.Band = append(p.Band, hcBandCell{HCBandDay: d, Title: dateFR(t) + " : " + bandLabels[d.Kind]})
				if d.Kind == jobs.DayOK {
					p.BandOK++
				}
			}
		}
		if flips, err := s.Store.HCFlips(ctx, b.Name, time.Time{}, 21); err == nil {
			for i, f := range flips {
				if i == 20 {
					break
				}
				row := hcFlipRow{At: f.At, Up: f.Up}
				if i+1 < len(flips) {
					row.Since = since(f.At.Sub(flips[i+1].At))
				}
				p.Flips = append(p.Flips, row)
			}
		}
	}
	links, _ := s.Store.HCLinks(ctx)
	taken := map[string]bool{}
	for _, l := range links {
		if l.UniqueKey != "" && l.Bucket != b.Name {
			taken[l.UniqueKey] = true
		}
	}
	for _, c := range checks {
		if taken[c.UniqueKey] || c.UniqueKey == p.Cell.Link.UniqueKey {
			continue
		}
		p.Choices = append(p.Choices, hcChoice{UniqueKey: c.UniqueKey, Label: jobs.CheckLabel(c), Tags: c.Tags, Suggested: c.Matches(b.Name)})
	}
	sort.SliceStable(p.Choices, func(i, j int) bool {
		if p.Choices[i].Suggested != p.Choices[j].Suggested {
			return p.Choices[i].Suggested
		}
		return p.Choices[i].Label < p.Choices[j].Label
	})
	return p
}

// since : durée d'un état, en clair et arrondie.
func since(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return plural(int(d/(24*time.Hour)), "jour")
	case d >= 2*time.Hour:
		return plural(int(d/time.Hour), "heure")
	}
	return plural(max(int(d/time.Minute), 1), "minute")
}

// hcCounts : postes d'un client par état de leur dernière sauvegarde.
type hcCounts struct {
	Configured             bool
	OK, Late, Down, Others int
	Untracked              int
}

func (s *Server) hcCountsFor(ctx context.Context, buckets []store.Bucket) hcCounts {
	h, _, _ := s.hcHeaderFor(ctx)
	c := hcCounts{Configured: h.Configured}
	for _, cell := range s.hcCells(ctx, buckets, h.Configured) {
		switch cell.Kind {
		case jobs.HCOK:
			c.OK++
		case jobs.HCGrace:
			c.Late++
		case jobs.HCDown, jobs.HCMissing:
			c.Down++
		case jobs.HCUntracked:
			c.Untracked++
		default:
			c.Others++
		}
	}
	return c
}

// duration : durée en secondes, en clair.
func duration(sec int) string {
	d := time.Duration(sec) * time.Second
	switch {
	case d%(24*time.Hour) == 0:
		return plural(int(d/(24*time.Hour)), "jour")
	case d%time.Hour == 0:
		return plural(int(d/time.Hour), "heure")
	case d%time.Minute == 0:
		return plural(int(d/time.Minute), "minute")
	}
	return plural(sec, "seconde")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// --- réglage de la clé ---------------------------------------------------------

func (s *Server) hcSettingsSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	again := func(msg string) {
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: msg, Data: s.settingsData(ctx)})
	}
	base, err := healthchecks.ValidateBase(r.PostFormValue("base"))
	if err != nil {
		again(err.Error())
		return
	}
	key := trim(r, "key")
	if !healthchecks.ValidKey(key) {
		again("Clé API healthchecks invalide : copier la clé en lecture seule (Settings › API Access du projet).")
		return
	}
	pw := r.PostFormValue("current")
	k, err := s.tryPassword(pw)
	if err != nil {
		_ = s.Store.Audit(ctx, "réglage healthchecks", "console", store.ResultError, "mot de passe maître incorrect")
		again("Mot de passe maître incorrect.")
		return
	}
	vctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	checks, err := (&healthchecks.Client{Base: base, Key: key, HTTP: s.HCClient}).Checks(vctx)
	switch {
	case errors.Is(err, healthchecks.ErrReadWrite):
		_ = s.Store.Audit(ctx, "réglage healthchecks", "console", store.ResultError, "clé en lecture et écriture refusée ("+base+")")
		again("Clé refusée : elle est en lecture et écriture. Créer une clé en lecture seule dans les réglages du projet healthchecks (Settings › API Access › Create read-only API key).")
		return
	case err != nil:
		again("Rien n'a été enregistré : " + err.Error())
		return
	}
	k.Healthchecks = key
	if err := s.Vault.Store(pw, k); err != nil {
		again(err.Error())
		return
	}
	old := s.hcBase(ctx)
	_ = s.Store.SetSetting(ctx, jobs.SettingHCBase, base)
	if old != base {
		_ = s.Store.SetSetting(ctx, jobs.SettingHCOKAt, "")
	}
	_ = s.Store.SetSetting(ctx, jobs.SettingHCError, "")
	_ = s.Store.Audit(ctx, "réglage healthchecks", "console", store.ResultOK,
		fmt.Sprintf("adresse %s, clé en lecture seule rangée dans le trousseau, %d check(s) lisible(s)", base, len(checks)))
	if o := s.current(); o != nil {
		o.hc.setKey(key, checks)
	}
	s.flash(r, fmt.Sprintf("Clé healthchecks en lecture seule enregistrée : %d check(s) dans le projet. Les postes dont le check porte le nom du bucket sont liés au relevé qui suit.", len(checks)))
	redirect(w, r, "/settings#healthchecks")
}

func (s *Server) hcRemoveSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pw := r.PostFormValue("current")
	k, err := s.tryPassword(pw)
	if err != nil {
		_ = s.Store.Audit(ctx, "retrait de la clé healthchecks", "console", store.ResultError, "mot de passe maître incorrect")
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: "Mot de passe maître incorrect.", Data: s.settingsData(ctx)})
		return
	}
	k.Healthchecks = ""
	if err := s.Vault.Store(pw, k); err != nil {
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: err.Error(), Data: s.settingsData(ctx)})
		return
	}
	_ = s.Store.Audit(ctx, "retrait de la clé healthchecks", "console", store.ResultOK, "")
	if o := s.current(); o != nil {
		o.hc.setKey("", nil)
	}
	s.flash(r, "Clé healthchecks retirée : les postes passent « non suivis ». Les liens restent, pour une prochaine clé du même projet.")
	redirect(w, r, "/settings#healthchecks")
}

// --- lien poste–check -----------------------------------------------------------

func (s *Server) hcLinkSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	back := "/buckets/" + name + "#sauvegarde"
	if _, err := s.Store.Bucket(ctx, name); errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	o := s.current()
	if o == nil {
		redirect(w, r, "/unlock")
		return
	}
	switch r.PostFormValue("action") {
	case "delier":
		if err := s.Store.UnlinkHC(ctx, name); err != nil {
			s.fail(w, r, err)
			return
		}
		_ = s.Store.Audit(ctx, "déliaison du check healthchecks", name, store.ResultOK, "")
		s.flash(r, "Poste délié de son check : il passe « non suivi » et ne sera plus lié automatiquement.")
	case "lier":
		key, checks, _ := o.hc.snapshot()
		if key == "" {
			s.flash(r, "Rien n'a été lié : régler d'abord la clé healthchecks (Réglages).")
			break
		}
		uk := trim(r, "unique_key")
		var found *healthchecks.Check
		for i := range checks {
			if checks[i].UniqueKey == uk {
				found = &checks[i]
			}
		}
		if found == nil {
			s.flash(r, "Rien n'a été lié : ce check n'est pas dans le dernier relevé du projet healthchecks.")
			break
		}
		err := s.Store.LinkHC(ctx, name, uk, store.HCLinkManual)
		if errors.Is(err, store.ErrHCTaken) {
			s.flash(r, "Rien n'a été lié : ce check est déjà lié à un autre poste. Le délier d'abord sur la page de ce poste.")
			break
		}
		if err != nil {
			s.fail(w, r, err)
			return
		}
		_ = s.Store.Audit(ctx, "lien au check healthchecks", name, store.ResultOK, "manuel : check "+jobs.CheckLabel(*found))
		// État et changements d'état tout de suite, sans attendre le prochain relevé.
		o.hc.flipsNow()
		if err := s.hcPoll(o); err != nil {
			s.flash(r, "Check lié ; le relevé a échoué ("+err.Error()+") : état au prochain relevé.")
			break
		}
		s.flash(r, "Check « "+jobs.CheckLabel(*found)+" » lié au poste.")
	default:
		http.Error(w, "action inconnue", http.StatusBadRequest)
		return
	}
	redirect(w, r, back)
}
