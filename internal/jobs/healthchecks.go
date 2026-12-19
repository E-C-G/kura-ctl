package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"
	_ "time/tzdata" // fuseau de Paris même sans base des fuseaux (Windows)

	"github.com/E-C-G/kura-ctl/internal/healthchecks"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// Réglages de healthchecks dans la table settings (sans la clé, rangée dans le coffre).
const (
	SettingHCBase    = "hc_base"     // adresse de l'API
	SettingHCOKAt    = "hc_ok_at"    // dernier relevé réussi (RFC 3339)
	SettingHCError   = "hc_error"    // erreur du dernier relevé ("" : réussi)
	SettingHCErrorAt = "hc_error_at" // date de cette erreur
)

// HCStaleAfter : sans relevé réussi depuis ce délai, un bandeau le signale.
const HCStaleAfter = time.Hour

// Lecture de l'état d'un poste (EVO-05).
const (
	HCOK        = "ok"
	HCGrace     = "grace"
	HCDown      = "down"
	HCPaused    = "paused"
	HCNew       = "new"
	HCMissing   = "missing"   // check lié introuvable chez healthchecks
	HCUnread    = "unread"    // lié, pas encore relevé
	HCUntracked = "untracked" // aucun check lié, bilan en webhook, ou healthchecks non réglé
)

// HCPoste est l'état de la dernière sauvegarde d'un poste, tel que la console le connaît.
type HCPoste struct {
	Kind    string
	Webhook bool          // bilan en webhook : jamais suivi par la console
	Link    store.HCLink  // UniqueKey vide : pas de check lié
	State   store.HCState // dernier relevé (ReadAt zéro : aucun)
}

// Fault : poste en défaut (en retard, en échec ou check introuvable).
func (p HCPoste) Fault() bool { return p.Kind == HCGrace || p.Kind == HCDown || p.Kind == HCMissing }

// Rank : ordre d'affichage, défauts en tête.
func (p HCPoste) Rank() int {
	switch p.Kind {
	case HCDown:
		return 0
	case HCMissing:
		return 1
	case HCGrace:
		return 2
	}
	return 3
}

// webhookBuckets : postes dont la configuration enregistrée envoie son bilan autrement
// que par healthchecks. Sans configuration (ou illisible), le poste peut être lié.
func webhookBuckets(ctx context.Context, st *store.Store, buckets []store.Bucket) map[string]bool {
	out := map[string]bool{}
	for _, b := range buckets {
		c, err := st.PosteConfig(ctx, b.Name)
		if err != nil {
			continue
		}
		if typ, ok := poste.ReportType(c.YAML, b.Platform); ok && typ != "" && typ != "healthchecks" {
			out[b.Name] = true
		}
	}
	return out
}

// HCPostes renvoie l'état de chaque poste suivi ; configured : une clé healthchecks est réglée.
func HCPostes(ctx context.Context, st *store.Store, buckets []store.Bucket, configured bool) (map[string]HCPoste, error) {
	links, err := st.HCLinks(ctx)
	if err != nil {
		return nil, err
	}
	states, err := st.HCStates(ctx)
	if err != nil {
		return nil, err
	}
	web := webhookBuckets(ctx, st, buckets)
	out := map[string]HCPoste{}
	for _, b := range buckets {
		p := HCPoste{Webhook: web[b.Name], Link: links[b.Name]}
		if p.Link.UniqueKey != "" {
			if s, ok := states[b.Name]; ok && s.UniqueKey == p.Link.UniqueKey {
				p.State = s
			}
		}
		switch {
		case !configured || p.Webhook || p.Link.UniqueKey == "":
			p.Kind = HCUntracked
		case p.State.ReadAt.IsZero():
			p.Kind = HCUnread
		case p.State.Status == store.HCMissing:
			p.Kind = HCMissing
		case p.State.Status == healthchecks.StatusUp:
			p.Kind = HCOK
		case p.State.Status == healthchecks.StatusGrace:
			p.Kind = HCGrace
		case p.State.Status == healthchecks.StatusDown:
			p.Kind = HCDown
		case p.State.Status == healthchecks.StatusPaused:
			p.Kind = HCPaused
		default:
			p.Kind = HCNew
		}
		out[b.Name] = p
	}
	return out, nil
}

// HCResult : résultat d'un relevé.
type HCResult struct {
	Checks []healthchecks.Check
	Linked []string // postes liés automatiquement à ce relevé
}

// PollHC relève l'état des checks, lie automatiquement les postes dont le check porte
// le nom du bucket, et enregistre l'état de chaque check lié. En cas d'erreur, l'état
// précédent reste et l'erreur est notée (sans la clé).
func PollHC(ctx context.Context, st *store.Store, c *healthchecks.Client, now time.Time) (HCResult, error) {
	checks, err := c.Checks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			_ = st.SetSetting(ctx, SettingHCError, err.Error())
			_ = st.SetSetting(ctx, SettingHCErrorAt, now.UTC().Format(time.RFC3339))
		}
		return HCResult{}, err
	}
	res := HCResult{Checks: checks}
	buckets, err := st.Buckets(ctx)
	if err != nil {
		return res, err
	}
	links, err := st.HCLinks(ctx)
	if err != nil {
		return res, err
	}
	taken := map[string]string{}
	for _, l := range links {
		if l.UniqueKey != "" {
			taken[l.UniqueKey] = l.Bucket
		}
	}
	web := webhookBuckets(ctx, st, buckets)
	byKey := map[string]healthchecks.Check{}
	for _, ch := range checks {
		byKey[ch.UniqueKey] = ch
	}
	prev, err := st.HCStates(ctx)
	if err != nil {
		return res, err
	}
	var states []store.HCState
	for _, b := range buckets {
		l, has := links[b.Name]
		if !has && !web[b.Name] {
			// Lien automatique : un seul check au nom du bucket, libre.
			var found []healthchecks.Check
			for _, ch := range checks {
				if ch.Matches(b.Name) {
					found = append(found, ch)
				}
			}
			if len(found) == 1 && taken[found[0].UniqueKey] == "" {
				ch := found[0]
				if err := st.LinkHC(ctx, b.Name, ch.UniqueKey, store.HCLinkAuto); err == nil {
					taken[ch.UniqueKey] = b.Name
					l = store.HCLink{Bucket: b.Name, UniqueKey: ch.UniqueKey, How: store.HCLinkAuto}
					res.Linked = append(res.Linked, b.Name)
					_ = st.Audit(ctx, "lien au check healthchecks", b.Name, store.ResultOK, "automatique : check "+checkLabel(ch))
				} else if !errors.Is(err, store.ErrHCTaken) {
					return res, err
				}
			}
		}
		if l.UniqueKey == "" {
			continue
		}
		hs := store.HCState{Bucket: b.Name, UniqueKey: l.UniqueKey, Status: store.HCMissing, ReadAt: now}
		if ch, ok := byKey[l.UniqueKey]; ok {
			hs = store.HCState{Bucket: b.Name, UniqueKey: ch.UniqueKey, Name: ch.Name, Slug: ch.Slug, Status: ch.Status,
				Started: ch.Started, LastPing: ch.LastPing, NextPing: ch.NextPing, Timeout: ch.Timeout,
				Schedule: ch.Schedule, TZ: ch.TZ, Grace: ch.Grace, ReadAt: now}
		}
		states = append(states, hs)
	}
	if err := st.SaveHCStates(ctx, states); err != nil {
		return res, err
	}
	// Jours relevés (lot 2) : un jour compte un succès quand le dernier signal avance
	// ce jour-là et que le check est up. Un /start n'avance pas le dernier signal
	// (healthchecks, Check.ping) ; un /fail l'avance, mais passe le check à down.
	today := ParisDay(now)
	for _, h := range states {
		if h.Status == store.HCMissing {
			continue
		}
		p, had := prev[h.Bucket]
		advanced := !h.LastPing.IsZero() && (!had || p.UniqueKey != h.UniqueKey || h.LastPing.After(p.LastPing))
		if advanced && h.Status == healthchecks.StatusUp {
			if err := st.NoteHCDay(ctx, h.Bucket, ParisDay(h.LastPing), true, ""); err != nil {
				return res, err
			}
		}
		if err := st.NoteHCDay(ctx, h.Bucket, today, false, h.Status); err != nil {
			return res, err
		}
	}
	_ = st.SetSetting(ctx, SettingHCOKAt, now.UTC().Format(time.RFC3339))
	_ = st.SetSetting(ctx, SettingHCError, "")
	return res, nil
}

func checkLabel(c healthchecks.Check) string {
	switch {
	case c.Slug != "" && c.Name != "" && c.Slug != c.Name:
		return fmt.Sprintf("%s (%s)", c.Name, c.Slug)
	case c.Name != "":
		return c.Name
	}
	return c.Slug
}

// CheckLabel : nom affiché d'un check.
func CheckLabel(c healthchecks.Check) string { return checkLabel(c) }

// HCStatus : état des relevés healthchecks.
type HCStatus struct {
	Base    string
	OKAt    time.Time // dernier relevé réussi
	Error   string    // erreur du dernier relevé
	ErrorAt time.Time
}

// Stale : aucun relevé réussi depuis plus d'une heure.
func (h HCStatus) Stale(now time.Time) bool {
	return h.OKAt.IsZero() && !h.ErrorAt.IsZero() || !h.OKAt.IsZero() && now.Sub(h.OKAt) > HCStaleAfter
}

// LoadHCStatus lit l'état des relevés.
func LoadHCStatus(ctx context.Context, st *store.Store) HCStatus {
	get := func(k string) string { v, _ := st.Setting(ctx, k, ""); return v }
	parse := func(v string) time.Time { t, _ := time.Parse(time.RFC3339, v); return t }
	h := HCStatus{Base: get(SettingHCBase), OKAt: parse(get(SettingHCOKAt)), Error: get(SettingHCError), ErrorAt: parse(get(SettingHCErrorAt))}
	if h.Base == "" {
		h.Base = healthchecks.DefaultBase
	}
	return h
}

// Paris : fuseau des jours relevés (comme le rapport mensuel).
var Paris = func() *time.Location {
	l, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err) // time/tzdata est embarqué
	}
	return l
}()

// ParisDay : jour de Paris d'un instant, AAAA-MM-JJ.
func ParisDay(t time.Time) string { return t.In(Paris).Format("2006-01-02") }

// HCFlipsEvery : intervalle des relevés des changements d'état.
const HCFlipsEvery = time.Hour

// PollHCFlips relève les changements d'état de chaque check lié et ajoute les nouveaux
// à l'historique de son poste. Un check introuvable est passé.
func PollHCFlips(ctx context.Context, st *store.Store, c *healthchecks.Client) (added int, err error) {
	links, err := st.HCLinks(ctx)
	if err != nil {
		return 0, err
	}
	buckets, err := st.Buckets(ctx)
	if err != nil {
		return 0, err
	}
	for _, b := range buckets {
		l := links[b.Name]
		if l.UniqueKey == "" {
			continue
		}
		flips, err := c.Flips(ctx, l.UniqueKey)
		if errors.Is(err, healthchecks.ErrCheckNotFound) {
			continue
		}
		if err != nil {
			return added, err
		}
		fs := make([]store.HCFlip, len(flips))
		for i, f := range flips {
			fs[i] = store.HCFlip{At: f.At, Up: f.Up}
		}
		n, err := st.AddHCFlips(ctx, b.Name, fs)
		if err != nil {
			return added, err
		}
		added += n
	}
	return added, nil
}

// Cases de la bande des jours.
const (
	DayOK     = "ok"     // au moins un succès
	DayFail   = "fail"   // échec (passage à down, ou down en fin de jour)
	DayNone   = "none"   // relevé, rien reçu
	DayUnread = "unread" // non relevé (console fermée)
	DayBefore = "before" // avant le suivi du poste
)

// HCBandDay : un jour de la bande.
type HCBandDay struct {
	Day  string
	Kind string
}

// HCBand renvoie les n derniers jours (de Paris) d'un poste, le plus ancien d'abord.
// since : début du suivi (lien au check) ; zéro : aucun.
func HCBand(ctx context.Context, st *store.Store, bucket string, since, now time.Time, n int) ([]HCBandDay, error) {
	end := now.In(Paris)
	start := time.Date(end.Year(), end.Month(), end.Day()-(n-1), 12, 0, 0, 0, Paris)
	from, to := start.Format("2006-01-02"), end.Format("2006-01-02")
	days, err := st.HCDays(ctx, bucket, from, to)
	if err != nil {
		return nil, err
	}
	byDay := map[string]store.HCDay{}
	for _, d := range days {
		byDay[d.Day] = d
	}
	flips, err := st.HCFlips(ctx, bucket, start.AddDate(0, 0, -1), 0)
	if err != nil {
		return nil, err
	}
	down := map[string]bool{}
	for _, f := range flips {
		if !f.Up {
			down[ParisDay(f.At)] = true
		}
	}
	sinceDay := ""
	if !since.IsZero() {
		sinceDay = ParisDay(since)
	}
	out := make([]HCBandDay, 0, n)
	for i := 0; i < n; i++ {
		day := start.AddDate(0, 0, i).Format("2006-01-02")
		d, read := byDay[day]
		k := DayUnread
		switch {
		case read && d.Success:
			k = DayOK
		case down[day] || read && d.EndStatus == healthchecks.StatusDown:
			k = DayFail
		case read:
			k = DayNone
		case sinceDay == "" || day < sinceDay:
			k = DayBefore
		}
		out = append(out, HCBandDay{Day: day, Kind: k})
	}
	return out, nil
}
