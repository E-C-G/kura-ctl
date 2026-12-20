package web

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"

	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// Vue d'ensemble « poste de garde » et page Clients (EVO-35, lot 2) : bandeau de la nuit,
// liste « à traiter » et une carte par client. Mêmes données qu'avant, regroupées.

// nightBand : bandeau « cette nuit » de la vue d'ensemble.
type nightBand struct {
	Total                       int // buckets suivis
	OK, Late, Down, Others, Off int // Off : non suivis
	Tone                        string
	Dash                        string // arc de l'anneau (stroke-dasharray), part des postes OK
}

// ringLen : circonférence du cercle de l'anneau (rayon 26 dans le gabarit).
const ringLen = 2 * math.Pi * 26

func nightOf(rows []bucketRow) nightBand {
	n := nightBand{Total: len(rows)}
	for _, r := range rows {
		switch r.HC.Kind {
		case jobs.HCOK:
			n.OK++
		case jobs.HCGrace:
			n.Late++
		case jobs.HCDown, jobs.HCMissing:
			n.Down++
		case jobs.HCUntracked:
			n.Off++
		default:
			n.Others++
		}
	}
	switch {
	case n.Down > 0:
		n.Tone = "crit"
	case n.Late > 0:
		n.Tone = "med"
	case n.OK > 0 && n.OK == n.Total:
		n.Tone = "ok"
	default:
		n.Tone = "info"
	}
	arc := 0.0
	if n.Total > 0 {
		arc = ringLen * float64(n.OK) / float64(n.Total)
	}
	n.Dash = fmt.Sprintf("%.2f %.2f", arc, ringLen)
	return n
}

// todoItem : une ligne de « à traiter ». Class et Label : la pastille.
type todoItem struct {
	Class, Label string
	Bucket       string
	Text         string
	Link         string
	LinkText     string
}

// todoOf : postes en défaut d'abord (dernière sauvegarde), puis les alertes de la console
// (écarts, clés, fiches à réimprimer), déjà triées par gravité.
func todoOf(rows []bucketRow, alerts []jobs.Alert) []todoItem {
	var out []todoItem
	for _, r := range rows {
		if r.HC.Fault() {
			out = append(out, todoItem{Class: r.HC.Class, Label: r.HC.Label, Bucket: r.Name,
				Text: "dernière sauvegarde : " + r.HC.Detail, Link: "/buckets/" + r.Name + "#sauvegarde", LinkText: "état de la sauvegarde"})
		}
	}
	for _, a := range alerts {
		out = append(out, todoItem{Class: "badge " + sevClass(a.Severity), Label: a.Severity, Bucket: a.Bucket,
			Text: a.Message, Link: a.Link, LinkText: a.LinkText})
	}
	return out
}

// clientDay : un jour de la bande d'un client (30 derniers jours).
type clientDay struct{ Kind, Title string }

// clientCard : carte d'un client, sur la vue d'ensemble et la page Clients.
type clientCard struct {
	Code, Name   string
	Postes       int
	Bytes        int64   // facturé au dernier jour connu
	Cost         float64 // coût mensuel estimé, hors minimum du compte
	HC           hcCounts
	Label, Class string // état du client (pastille)
	BySeverity   map[string]int
	Unaudited    int
	Band         []clientDay
	BandOK       int // jours où tous les postes suivis ont réussi
}

// CardDays : profondeur de la bande d'une carte client.
const CardDays = 30

func (s *Server) clientCards(ctx context.Context, rows []bucketRow, configured bool) []clientCard {
	names := map[string]string{}
	if cs, err := s.Store.Clients(ctx); err == nil {
		for _, c := range cs {
			names[c.Code] = c.Name
		}
	}
	by := map[string]*clientCard{}
	bands := map[string][][]jobs.HCBandDay{}
	var order []string
	for _, r := range rows {
		c := by[r.ClientCode]
		if c == nil {
			c = &clientCard{Code: r.ClientCode, Name: names[r.ClientCode], BySeverity: map[string]int{}, HC: hcCounts{Configured: configured}}
			by[r.ClientCode] = c
			order = append(order, r.ClientCode)
		}
		c.Postes++
		c.Bytes += r.Last.PaddedBytes
		c.Cost += r.MonthCost
		for sev, n := range r.BySeverity {
			c.BySeverity[sev] += n
		}
		if r.AuditedAt.IsZero() {
			c.Unaudited++
		}
		switch r.HC.Kind {
		case jobs.HCOK:
			c.HC.OK++
		case jobs.HCGrace:
			c.HC.Late++
		case jobs.HCDown, jobs.HCMissing:
			c.HC.Down++
		case jobs.HCUntracked:
			c.HC.Untracked++
		default:
			c.HC.Others++
		}
		if configured && r.HC.Link.UniqueKey != "" {
			if b, err := jobs.HCBand(ctx, s.Store, r.Name, r.HC.Link.LinkedAt, s.now(), CardDays); err == nil {
				bands[r.ClientCode] = append(bands[r.ClientCode], b)
			}
		}
	}
	sort.Strings(order)
	out := make([]clientCard, 0, len(order))
	for _, code := range order {
		c := by[code]
		switch {
		case !configured || c.HC.Untracked == c.Postes:
			c.Label, c.Class = "non suivi", "badge muted"
		case c.HC.Down > 0:
			c.Label, c.Class = fmt.Sprintf("%d en échec", c.HC.Down), "badge sev-critique"
		case c.HC.Late > 0:
			c.Label, c.Class = fmt.Sprintf("%d en retard", c.HC.Late), "badge sev-moyenne"
		case c.HC.OK == c.Postes:
			c.Label, c.Class = "OK", "badge ok"
		default:
			c.Label, c.Class = fmt.Sprintf("%d OK", c.HC.OK), "badge muted"
		}
		c.Band, c.BandOK = mergeBands(bands[code])
		out = append(out, *c)
	}
	// Clients qui demandent une action d'abord, dans l'ordre alphabétique sinon.
	sort.SliceStable(out, func(i, j int) bool { return cardRank(out[i]) < cardRank(out[j]) })
	return out
}

func cardRank(c clientCard) int {
	switch {
	case c.HC.Down > 0:
		return 0
	case c.HC.Late > 0:
		return 1
	}
	return 2
}

// mergeBands réunit les bandes des postes d'un client, jour par jour : échec si un poste
// a échoué, succès si tous les postes suivis ce jour-là ont réussi.
func mergeBands(bands [][]jobs.HCBandDay) ([]clientDay, int) {
	if len(bands) == 0 {
		return nil, 0
	}
	n := len(bands[0])
	out := make([]clientDay, n)
	okDays := 0
	for i := 0; i < n; i++ {
		var ok, fail, none, unread, tracked int
		day := bands[0][i].Day
		for _, b := range bands {
			if i >= len(b) {
				continue
			}
			switch b[i].Kind {
			case jobs.DayOK:
				ok++
			case jobs.DayFail:
				fail++
			case jobs.DayNone:
				none++
			case jobs.DayUnread:
				unread++
			}
			if b[i].Kind != jobs.DayBefore {
				tracked++
			}
		}
		kind := jobs.DayBefore
		switch {
		case fail > 0:
			kind = jobs.DayFail
		case tracked > 0 && ok == tracked:
			kind = jobs.DayOK
		case none > 0:
			kind = jobs.DayNone
		case unread > 0:
			kind = jobs.DayUnread
		}
		if kind == jobs.DayOK {
			okDays++
		}
		title := day + " : " + bandLabels[kind]
		if tracked > 0 {
			title = fmt.Sprintf("%s : %d poste(s) sur %d avec une sauvegarde réussie", day, ok, tracked)
		}
		out[i] = clientDay{Kind: kind, Title: title}
	}
	return out, okDays
}

// --- page Clients -------------------------------------------------------------------

type clientsData struct {
	Cards  []clientCard
	Others []store.Client // clients sans bucket suivi
	HC     hcHeader
	Cur    string
}

func (s *Server) clientsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p := s.pricing(ctx)
	ov, err := jobs.BuildOverview(ctx, s.Store, p, s.now())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, hc := s.overviewRows(ctx, ov)
	d := clientsData{Cards: s.clientCards(ctx, rows, hc.Configured), HC: hc, Cur: p.Currency}
	seen := map[string]bool{}
	for _, c := range d.Cards {
		seen[c.Code] = true
	}
	if cs, err := s.Store.Clients(ctx); err == nil {
		for _, c := range cs {
			if !seen[c.Code] {
				d.Others = append(d.Others, c)
			}
		}
	}
	s.render(w, r, "clients", view{Title: "Clients", Nav: "clients", Data: d})
}
