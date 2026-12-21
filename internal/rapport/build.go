// Package rapport produit le rapport mensuel d'un client (EVO-13) : un document par
// client et par mois calendaire, à l'heure de Paris, en version client (à remettre) ou
// interne (coût Wasabi, marge, clés, notes de poste), en français ou en anglais.
//
// Tout vient de la base de la console : usage quotidien des buckets, réglages au
// dernier relevé, clés des postes, dernière fiche de restauration remise, prix de vente
// du client. Rien n'est lu chez Wasabi ni sur les postes, et la console ne lit jamais le
// contenu des buckets. Le document est un fiche.Doc : la page de la console, le PDF et
// la commande kura-ctl report le rendent à l'identique.
//
// Lot 1 : ce que la console sait déjà. Lot 2 : les sauvegardes réussies (EVO-05).
// Lot 3 : le dernier test de restauration, d'après les certificats de PRA importés
// (EVO-22). Un poste que la console ne suit pas est annoncé « non suivi par la console ».
package rapport

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // fuseau de Paris même sans base des fuseaux (Windows)

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/certificat"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// Paris : fuseau des mois du rapport.
var Paris = func() *time.Location {
	l, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		panic(err) // time/tzdata est embarqué
	}
	return l
}()

// Month : un mois calendaire.
type Month struct {
	Year  int
	Month time.Month
}

// ParseMonth lit AAAA-MM.
func ParseMonth(s string) (Month, error) {
	t, err := time.ParseInLocation("2006-01", strings.TrimSpace(s), Paris)
	if err != nil {
		return Month{}, fmt.Errorf("mois invalide %q : AAAA-MM attendu (par exemple 2026-11)", s)
	}
	return Month{t.Year(), t.Month()}, nil
}

// Previous : le mois précédant now (heure de Paris), proposé par défaut.
func Previous(now time.Time) Month {
	t := now.In(Paris)
	p := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, Paris).AddDate(0, -1, 0)
	return Month{p.Year(), p.Month()}
}

func (m Month) String() string { return fmt.Sprintf("%04d-%02d", m.Year, int(m.Month)) }

func (m Month) start() time.Time { return time.Date(m.Year, m.Month, 1, 0, 0, 0, 0, Paris) }

// Days : les jours du mois, AAAA-MM-JJ.
func (m Month) Days() []string {
	var out []string
	for d := m.start(); d.Month() == m.Month; d = d.AddDate(0, 0, 1) {
		out = append(out, d.Format("2006-01-02"))
	}
	return out
}

// Finished : le mois est terminé à l'heure de Paris.
func (m Month) Finished(now time.Time) bool { return !now.Before(m.start().AddDate(0, 1, 0)) }

// Variant : version du rapport.
type Variant string

const (
	ForClient Variant = "client"  // à remettre au client
	Internal  Variant = "interne" // ne sort pas de chez l'éditeur
)

// ParseVariant : interne si demandé, client sinon.
func ParseVariant(s string) Variant {
	if strings.EqualFold(strings.TrimSpace(s), string(Internal)) {
		return Internal
	}
	return ForClient
}

// BucketReport : un bucket du client pour le mois.
type BucketReport struct {
	Name    string
	Poste   string
	Removed time.Time // zéro : suivi ; sinon retiré du suivi à cette date
	// Jours du mois où le bucket était suivi (de son import, ou de son premier relevé,
	// à son retrait), et ceux d'entre eux sans relevé.
	Expected int
	Missing  []string
	Recorded int
	// Stockage actif (arrondi et métadonnées, comme Wasabi le facture).
	StartBytes, EndBytes int64
	AvgBytes             float64 // moyenne des jours relevés
	Objects              int64   // au dernier jour relevé
	DeletedAvgBytes      float64 // supprimé encore facturé, moyenne des jours relevés
	UploadBytes          int64
	DownloadBytes        int64
	Series               []float64 // stockage actif jour par jour ; NaN : sans relevé
	// Protection : réglages au dernier relevé (nil : jamais relevés).
	Settings   *wasabi.Settings
	Deviations []wasabi.Deviation
	AuditedAt  time.Time
	AuditError string
	FicheAt    time.Time // dernière fiche de restauration remise (zéro : jamais)
	Notes      store.PosteNotes
	Keys       []store.AccessKey
	Backups    *Backups // sauvegardes réussies (EVO-05) ; nil : poste non suivi
	Restore    *Restore // tests de restauration certifiés (EVO-22) ; nil : poste non suivi
}

// Restore : tests de restauration du poste certifiés par les certificats de PRA
// importés (EVO-22), vus à la fin du mois (ou à l'instant pour un mois en cours). Un
// certificat signé par une clé révoquée n'a plus de valeur : il est écarté.
type Restore struct {
	Last      *store.Certificate // dernier test certifié avant la fin du mois ; nil : aucun
	RTO       *pra.RTO           // mesures du dernier test (nil : certificat illisible)
	InMonth   int                // tests certifiés pendant le mois
	StaleDays int                // seuil « trop ancien » : fréquence du test + 7 jours, ou 90 jours
	Stale     bool               // à la fin du mois, le dernier test est plus ancien que le seuil
	NoCert    bool               // clé de signature en service depuis plus que le seuil, sans test certifié
	KeySince  time.Time          // mise en service de la première clé de signature (zéro : aucune)
	Revoked   int                // certificats écartés : signés par une clé révoquée
	Agent     string             // kura-agent qui a produit le dernier certificat ("" : illisible)
	Unchecked []string           // jobs « ok » du dernier test sans fichier contrôlé dans son contenu
}

// Backups : sauvegardes réussies du poste dans le mois, d'après les relevés de l'état
// des postes (EVO-05, table hc_days, jours de Paris). Un jour où la console était fermée
// n'est pas relevé : il ne compte ni en succès ni en échec.
type Backups struct {
	Read        int    // jours relevés
	SuccessDays int    // dont jours avec au moins une sauvegarde réussie
	Last        string // dernier jour avec une réussite (AAAA-MM-JJ) ; vide : aucune
	LongestGap  int    // plus long trou : jours relevés consécutifs sans réussite
	Unread      int    // jours du mois où le bucket était suivi, non relevés
}

// billedBytes : part du bucket dans le volume moyen du mois du client : sa moyenne
// des jours relevés, au prorata des jours du mois où il était suivi.
func (b BucketReport) billedBytes(monthDays int) float64 {
	if b.Recorded == 0 || monthDays == 0 {
		return 0
	}
	return b.AvgBytes * float64(b.Expected) / float64(monthDays)
}

// Amount : montant du mois au prix de vente du client.
type Amount struct {
	Postes      int
	PerPoste    *float64
	BilledTB    float64
	PerTB       *float64
	Subtotal    float64
	Minimum     *float64
	MinimumUsed bool // le minimum est plus élevé que le calcul
	Total       float64
}

// Cost : coût Wasabi estimé du client pour le mois (version interne).
type Cost struct {
	Days         int     // journées du compte relevées dans le mois
	Total        float64 // part du client, minimum compris
	MinimumShare float64 // dont part du minimum d'1 To du compte
	Currency     string
	PerTB        float64
}

// Report : les chiffres du rapport d'un client pour un mois.
type Report struct {
	Client   store.Client
	Month    Month
	Finished bool
	Buckets  []BucketReport
	Postes   []string // postes facturés : au moins un bucket suivi pendant le mois
	BilledTB float64  // volume moyen du mois (To de 1024 Go)
	Price    store.SalePrice
	Amount   *Amount // nil : aucun prix réglé
	Cost     Cost
}

func dayOf(t time.Time) string { return t.In(Paris).Format("2006-01-02") }

// Build calcule le rapport d'un client pour un mois à partir de la base.
func Build(ctx context.Context, st *store.Store, code string, m Month, now time.Time) (Report, error) {
	c, err := st.Client(ctx, code)
	if err != nil {
		return Report{}, err
	}
	r := Report{Client: c, Month: m, Finished: m.Finished(now)}
	if r.Price, err = st.SalePrice(ctx, code); err != nil {
		return r, err
	}
	days := m.Days()
	first, last := days[0], days[len(days)-1]
	// Jours qui peuvent avoir un relevé : pas aujourd'hui ni après (mois en cours).
	until := last
	if y := dayOf(now.AddDate(0, 0, -1)); y < until {
		until = y
	}
	// Usage de tout le compte : le minimum d'1 To se partage entre les clients.
	all, err := st.UsageRange(ctx, "", first, last)
	if err != nil {
		return r, err
	}
	byBucket := map[string][]store.Usage{}
	for _, u := range all {
		byBucket[u.Bucket] = append(byBucket[u.Bucket], u)
	}
	buckets, err := st.ClientBuckets(ctx, code)
	if err != nil {
		return r, err
	}
	mine := map[string]bool{}
	postes := map[string]bool{}
	links, err := st.HCLinks(ctx)
	if err != nil {
		return r, err
	}
	for _, b := range buckets {
		rows := byBucket[b.Name]
		from := dayOf(b.ImportedAt)
		if len(rows) > 0 && rows[0].Day < from {
			from = rows[0].Day
		}
		from = maxStr(from, first)
		to := until
		if !b.RemovedAt.IsZero() {
			to = minStr(to, dayOf(b.RemovedAt))
		}
		if from > to && len(rows) == 0 { // pas suivi pendant le mois
			continue
		}
		mine[b.Name] = true
		br := BucketReport{Name: b.Name, Poste: b.Poste, Removed: b.RemovedAt, Series: make([]float64, len(days))}
		have := map[string]store.Usage{}
		for _, u := range rows {
			have[u.Day] = u
		}
		var sum, del float64
		for i, d := range days {
			u, ok := have[d]
			if !ok {
				br.Series[i] = math.NaN()
				if d >= from && d <= to {
					br.Expected++
					br.Missing = append(br.Missing, d)
				}
				continue
			}
			br.Expected++
			active := u.PaddedBytes + u.MetadataBytes
			br.Series[i] = float64(active)
			if br.Recorded == 0 {
				br.StartBytes = active
			}
			br.Recorded++
			br.EndBytes, br.Objects = active, u.Objects
			sum += float64(active)
			del += float64(u.DeletedBytes)
			br.UploadBytes += u.UploadBytes
			br.DownloadBytes += u.DownloadBytes
		}
		if br.Recorded > 0 {
			br.AvgBytes, br.DeletedAvgBytes = sum/float64(br.Recorded), del/float64(br.Recorded)
		}
		if b.SettingsJSON != "" {
			var s wasabi.Settings
			if json.Unmarshal([]byte(b.SettingsJSON), &s) == nil {
				br.Settings = &s
			}
		}
		if b.DeviationsJSON != "" {
			_ = json.Unmarshal([]byte(b.DeviationsJSON), &br.Deviations)
		}
		br.AuditedAt, br.AuditError = b.AuditedAt, b.AuditError
		if f, err := st.FichesIssued(ctx, b.Name); err == nil {
			br.FicheAt = f["fiche"].At
		}
		if br.Notes, err = st.PosteNotes(ctx, b.Name); err != nil {
			return r, err
		}
		if br.Keys, err = st.Keys(ctx, b.Name); err != nil {
			return r, err
		}
		if br.Backups, err = backups(ctx, st, b.Name, links[b.Name].UniqueKey != "", days, from, to); err != nil {
			return r, err
		}
		if br.Restore, err = restore(ctx, st, b, m, now); err != nil {
			return r, err
		}
		p := b.Poste
		if p == "" {
			p = b.Name
		}
		postes[p] = true
		r.BilledTB += br.billedBytes(len(days)) / jobs.TB
		r.Buckets = append(r.Buckets, br)
	}
	for p := range postes {
		r.Postes = append(r.Postes, p)
	}
	sort.Strings(r.Postes)
	if r.Price.Set() {
		a := &Amount{Postes: len(r.Postes), PerPoste: r.Price.PerPoste, BilledTB: r.BilledTB, PerTB: r.Price.PerTB, Minimum: r.Price.Minimum}
		if a.PerPoste != nil {
			a.Subtotal += float64(a.Postes) * *a.PerPoste
		}
		if a.PerTB != nil {
			a.Subtotal += round2(a.BilledTB * *a.PerTB)
		}
		a.Subtotal = round2(a.Subtotal)
		a.Total = a.Subtotal
		if a.Minimum != nil && *a.Minimum > a.Total {
			a.Total, a.MinimumUsed = *a.Minimum, true
		}
		r.Amount = a
	}
	r.Cost = clientCost(all, mine, clientOf(ctx, st), jobs.LoadPricing(ctx, st))
	return r, nil
}

// backups : sauvegardes réussies d'un bucket du jour from au jour to. nil : le poste
// n'est pas lié à un check et n'a aucun jour relevé dans le mois.
func backups(ctx context.Context, st *store.Store, bucket string, linked bool, days []string, from, to string) (*Backups, error) {
	hd, err := st.HCDays(ctx, bucket, days[0], days[len(days)-1])
	if err != nil {
		return nil, err
	}
	if len(hd) == 0 && !linked {
		return nil, nil
	}
	b := &Backups{}
	read := map[string]bool{}
	gap := 0
	for _, d := range hd {
		read[d.Day] = true
		b.Read++
		if d.Success {
			b.SuccessDays++
			b.Last = d.Day
			gap = 0
			continue
		}
		gap++
		b.LongestGap = max(b.LongestGap, gap)
	}
	for _, d := range days {
		if d >= from && d <= to && !read[d] {
			b.Unread++
		}
	}
	return b, nil
}

// restore : tests de restauration certifiés d'un bucket, vus à la fin du mois m (ou à
// now pour un mois en cours). nil : le poste n'a ni certificat ni clé de signature mise
// en service, il ne peut pas en produire.
func restore(ctx context.Context, st *store.Store, b store.Bucket, m Month, now time.Time) (*Restore, error) {
	end := m.start().AddDate(0, 1, 0)
	at := end
	if now.Before(at) {
		at = now
	}
	keys, err := st.SigningKeys(ctx, b.Name)
	if err != nil {
		return nil, err
	}
	certs, err := st.Certificates(ctx, b.Name) // le plus récent d'abord
	if err != nil {
		return nil, err
	}
	// Même règle que la page du bucket et la vue d'ensemble : certificat d'une clé
	// révoquée écarté (certificat.Revocations).
	revoked := certificat.Revocations(keys)
	r := &Restore{}
	for _, k := range keys {
		if k.Status == store.SigningRevoked {
			continue
		}
		if k.Status == store.SigningPending || k.ActivatedAt.IsZero() || !k.ActivatedAt.Before(at) {
			continue
		}
		if r.KeySince.IsZero() || k.ActivatedAt.Before(r.KeySince) {
			r.KeySince = k.ActivatedAt
		}
	}
	for i := range certs {
		c := certs[i]
		if !c.TestedAt.Before(at) {
			continue
		}
		if _, ok := revoked[c.Fingerprint]; ok {
			r.Revoked++
			continue
		}
		if r.Last == nil {
			r.Last = &c
		}
		if !c.TestedAt.Before(m.start()) {
			r.InMonth++
		}
	}
	if r.Last == nil && r.KeySince.IsZero() && r.Revoked == 0 {
		return nil, nil
	}
	var every time.Duration
	if pc, err := st.PosteConfig(ctx, b.Name); err == nil {
		if plan, ok := poste.VerifyOf(pc.YAML, b.Platform); ok {
			every = plan.Every
		}
	}
	stale := certificat.StaleAfter(every)
	r.StaleDays = int(stale.Hours() / 24)
	if r.Last != nil {
		r.Stale = at.Sub(r.Last.TestedAt) > stale
		if full, err := st.Certificate(ctx, b.Name, r.Last.Digest); err == nil {
			if _, p, err := pra.Parse(full.Signed); err == nil {
				r.RTO = &p.RTO
				r.Agent, r.Unchecked = p.Versions.Agent, certificat.UncheckedJobs(p)
			}
		}
	} else if !r.KeySince.IsZero() {
		r.NoCert = at.Sub(r.KeySince) > stale
	}
	return r, nil
}

// clientOf : client de chaque bucket connu, suivi ou retiré.
func clientOf(ctx context.Context, st *store.Store) map[string]string {
	out := map[string]string{}
	for _, list := range []func(context.Context) ([]store.Bucket, error){st.Buckets, st.RemovedBuckets} {
		bs, _ := list(ctx)
		for _, b := range bs {
			out[b.Name] = b.ClientCode
		}
	}
	return out
}

// clientCost : part du client dans le coût Wasabi estimé du mois, selon la formule de
// la vue d'ensemble (jobs.BilledDay) : chaque jour, le compte paie max(actif, 1 To) +
// supprimé ; le client paie son actif et son supprimé, plus une part du complément
// jusqu'à 1 To au prorata de son actif ce jour-là (à parts égales entre les clients
// présents si le compte est vide). La somme des parts de tous les clients égale le coût
// du compte.
func clientCost(all []store.Usage, mine map[string]bool, owner map[string]string, p jobs.Pricing) Cost {
	type day struct {
		active, deleted, myActive, myDeleted float64
		clients                              map[string]bool
	}
	perDay := map[string]*day{}
	for _, u := range all {
		d := perDay[u.Day]
		if d == nil {
			d = &day{clients: map[string]bool{}}
			perDay[u.Day] = d
		}
		a, del := float64(u.PaddedBytes+u.MetadataBytes)/jobs.TB, float64(u.DeletedBytes)/jobs.TB
		d.active += a
		d.deleted += del
		d.clients[owner[u.Bucket]] = true
		if mine[u.Bucket] {
			d.myActive += a
			d.myDeleted += del
			d.clients["\x00moi"] = true
		}
	}
	c := Cost{Days: len(perDay), Currency: p.Currency, PerTB: p.PerTB}
	if c.Days == 0 {
		return c
	}
	var total, minShare float64
	for _, d := range perDay {
		share := d.myActive + d.myDeleted
		if _, min := jobs.BilledDay(d.active, d.deleted); min {
			extra := jobs.MinBilledTB - d.active
			var part float64
			switch {
			case d.active > 0:
				part = extra * d.myActive / d.active
			case d.clients["\x00moi"]:
				n := len(d.clients) - 1
				if n < 1 {
					n = 1
				}
				part = extra / float64(n)
			}
			share += part
			minShare += part
		}
		total += share
	}
	c.Total = total / float64(c.Days) * p.PerTB
	c.MinimumShare = minShare / float64(c.Days) * p.PerTB
	return c
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func maxStr(a, b string) string {
	if a > b {
		return a
	}
	return b
}

func minStr(a, b string) string {
	if a < b {
		return a
	}
	return b
}
