package rapport

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/certificat"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/kit"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// Issue : ce qui accompagne un rapport produit.
type Issue struct {
	Date       time.Time         // date d'émission
	Version    int               // 0 ou 1 : premier rapport de ce mois ; 2 et plus : « version N »
	Letterhead *fiche.Letterhead // en-tête de l'entreprise (nil : aucun)
	NoBrand    bool              // PDF sans la marque « Sauvegarde Kura »
}

// NotTracked : ce que dit le rapport d'une partie que la console ne suit pas encore.
func NotTracked(l fiche.Lang) string {
	return pick(l, "Non suivi par la console.", "Not tracked by the console.")
}

func pick(l fiche.Lang, fr, en string) string {
	if l == fiche.EN {
		return en
	}
	return fr
}

var monthsFR = []string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
var monthsShortFR = []string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}

// Label : le mois en toutes lettres.
func (m Month) Label(l fiche.Lang) string {
	if l == fiche.EN {
		return m.start().Format("January 2006")
	}
	return fmt.Sprintf("%s %d", monthsFR[m.Month-1], m.Year)
}

func date(l fiche.Lang, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	t = t.In(Paris)
	if l == fiche.EN {
		return t.Format("2 Jan 2006")
	}
	return fmt.Sprintf("%d %s %d", t.Day(), monthsShortFR[t.Month()-1], t.Year())
}

func dayLabel(l fiche.Lang, d string) string {
	t, err := time.ParseInLocation("2006-01-02", d, Paris)
	if err != nil {
		return d
	}
	return date(l, t)
}

// num : nombre à deux décimales, virgule en français.
func num(l fiche.Lang, f float64, prec int) string {
	s := fmt.Sprintf("%.*f", prec, f)
	if l == fiche.FR {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

func euros(l fiche.Lang, f float64) string {
	if l == fiche.EN {
		return "€" + num(l, f, 2)
	}
	return num(l, f, 2) + " €"
}

func money(l fiche.Lang, f float64, cur string) string {
	if cur == "€" || strings.EqualFold(cur, "EUR") {
		return euros(l, f)
	}
	return num(l, f, 2) + " " + cur
}

// size : taille en base 1024, comme la facturation Wasabi.
func size(l fiche.Lang, b float64) string {
	units := []string{"o", "Ko", "Mo", "Go", "To", "Po"}
	if l == fiche.EN {
		units = []string{"B", "KB", "MB", "GB", "TB", "PB"}
	}
	i := 0
	for math.Abs(b) >= 1024 && i < len(units)-1 {
		b /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", int64(b), units[0])
	}
	return num(l, b, 2) + " " + units[i]
}

func count(l fiche.Lang, n int64) string {
	s := fmt.Sprintf("%d", n)
	sep := ","
	if l == fiche.FR {
		sep = "\u202f"
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 && c != '-' {
			b.WriteString(sep)
		}
		b.WriteRune(c)
	}
	return b.String()
}

// Number : numéro du rapport, par exemple ACME-2026-11.
func (r Report) Number() string { return strings.ToUpper(r.Client.Code) + "-" + r.Month.String() }

// clientLabel : nom et code du client.
func (r Report) clientLabel() string {
	if r.Client.Name != "" && r.Client.Name != r.Client.Code {
		return r.Client.Name + " (" + r.Client.Code + ")"
	}
	return r.Client.Code
}

// Points : ce qui demande attention (synthèse) ; vide : tout est en ordre.
func (r Report) Points(l fiche.Lang) []string {
	var out []string
	for _, b := range r.Buckets {
		for _, d := range b.Deviations {
			if d.Severity == wasabi.Critical || d.Severity == wasabi.High {
				out = append(out, b.Name+" : "+pick(l, d.Message, "setting differs from the standard model ("+d.Code+")"))
			}
		}
		if b.Settings == nil && b.Removed.IsZero() {
			out = append(out, b.Name+" : "+pick(l, "réglages jamais relevés", "settings never read"))
		}
		if n := len(b.Missing); n > 0 {
			out = append(out, b.Name+" : "+missingText(l, n))
		}
		if bk := b.Backups; bk != nil && bk.Read > bk.SuccessDays {
			out = append(out, posteName(b)+" : "+fmt.Sprintf(pick(l, "%s sans sauvegarde réussie", "%s without a successful backup"), daysText(l, bk.Read-bk.SuccessDays)))
		}
		if rs := b.Restore; rs != nil {
			switch {
			case rs.Stale:
				out = append(out, posteName(b)+" : "+fmt.Sprintf(pick(l, "dernier test de restauration certifié le %s, plus ancien que le seuil de %s",
					"last certified restore test on %s, older than the %s threshold"), date(l, rs.Last.TestedAt), daysText(l, rs.StaleDays)))
			case rs.NoCert:
				out = append(out, posteName(b)+" : "+pick(l, "aucun test de restauration certifié", "no certified restore test"))
			}
			if rs.Last != nil && rs.Last.Result == pra.ResultPartial {
				out = append(out, posteName(b)+" : "+pick(l, "dernier test de restauration partiel", "last restore test partial"))
			}
		}
	}
	return out
}

func daysText(l fiche.Lang, n int) string {
	if n == 1 {
		return pick(l, "1 jour", "1 day")
	}
	return fmt.Sprintf(pick(l, "%d jours", "%d days"), n)
}

// backupsSection : sauvegardes réussies par poste (lot 2, EVO-05).
func (r Report) backupsSection(d *fiche.Doc, l fiche.Lang) {
	s := add(d, "sauvegardes", pick(l, "Sauvegardes réussies", "Successful backups"))
	var rows [][]string
	tracked := false
	for _, b := range r.Buckets {
		bk := b.Backups
		if bk == nil {
			rows = append(rows, []string{posteName(b), b.Name, pick(l, "non suivi par la console", "not tracked by the console"), "", "", ""})
			continue
		}
		tracked = true
		if bk.Read == 0 {
			rows = append(rows, []string{posteName(b), b.Name, pick(l, "aucun jour relevé", "no day read"), "—", "—", daysText(l, bk.Unread)})
			continue
		}
		last := pick(l, "aucune ce mois-ci", "none this month")
		if bk.Last != "" {
			last = dayLabel(l, bk.Last)
		}
		gap := pick(l, "aucun", "none")
		if bk.LongestGap > 0 {
			gap = daysText(l, bk.LongestGap)
		}
		unread := "0"
		if bk.Unread > 0 {
			unread = daysText(l, bk.Unread)
		}
		rows = append(rows, []string{posteName(b), b.Name, fmt.Sprintf(pick(l, "%d sur %d jours relevés", "%d of %d days read"), bk.SuccessDays, bk.Read), last, gap, unread})
	}
	if !tracked {
		s.para(NotTracked(l) + " " + pick(l, "Aucun poste de ce client n'est lié à un contrôle de ses sauvegardes.", "None of this client's machines is linked to a backup check."))
		return
	}
	s.table([]string{pick(l, "Poste", "Machine"), "Bucket", pick(l, "Jours avec une sauvegarde réussie", "Days with a successful backup"),
		pick(l, "Dernière réussite", "Last success"), pick(l, "Plus long trou", "Longest gap"), pick(l, "Jours non relevés", "Days not read")}, rows)
	s.para(pick(l, "Chaque jour où la console a relevé l'état des postes, elle note si au moins une sauvegarde a réussi. Un jour non relevé (console fermée) ne compte ni en réussite ni en échec ; le plus long trou compte les jours relevés consécutifs sans réussite.",
		"Each day the console reads the machines' status, it notes whether at least one backup succeeded. A day not read (console closed) counts neither as a success nor as a failure; the longest gap counts consecutive days read without a success."))
}

// restoreSection : dernier test de restauration par poste (lot 3), d'après les
// certificats de PRA importés et vérifiés par la console (EVO-22).
func (r Report) restoreSection(d *fiche.Doc, v Variant, l fiche.Lang) {
	s := add(d, "restauration", pick(l, "Dernier test de restauration", "Last restore test"))
	var rows [][]string
	var notes []string
	tracked := false
	for _, b := range r.Buckets {
		rs := b.Restore
		if rs == nil {
			rows = append(rows, []string{posteName(b), b.Name, pick(l, "non suivi par la console", "not tracked by the console"), "", "", "", ""})
			continue
		}
		tracked = true
		if v == Internal && rs.Revoked > 0 {
			notes = append(notes, posteName(b)+" : "+fmt.Sprintf(pick(l, "%d certificat(s) écarté(s), signé(s) par une clé de signature révoquée", "%d certificate(s) set aside, signed by a revoked signing key"), rs.Revoked))
		}
		c := rs.Last
		if c == nil {
			state := pick(l, "aucun test certifié", "no certified test")
			if !rs.KeySince.IsZero() && !rs.NoCert {
				state += fmt.Sprintf(pick(l, " (poste équipé depuis le %s)", " (machine equipped since %s)"), date(l, rs.KeySince))
			}
			rows = append(rows, []string{posteName(b), b.Name, state, "—", "—", "—", "0"})
			continue
		}
		when := date(l, c.TestedAt)
		if rs.Stale {
			when += pick(l, " (trop ancien)", " (too old)")
		}
		duration := "—"
		if rto := rs.RTO; rto != nil {
			duration = durationText(l, rto.DurationS)
			if rto.Bytes > 0 {
				note := fmt.Sprintf(pick(l, "durée mesurée sur un échantillon de %s", "duration measured on a sample of %s"), size(l, float64(rto.Bytes)))
				if rto.EstimatedFullS > 0 {
					note += fmt.Sprintf(pick(l, " ; restauration complète estimée à %s au même débit (estimation)", "; full restore estimated at %s at the same rate (estimate)"), durationText(l, rto.EstimatedFullS))
				}
				notes = append(notes, posteName(b)+" : "+note)
			}
		}
		if len(rs.Unchecked) > 0 {
			notes = append(notes, posteName(b)+" : "+fmt.Sprintf(pick(l, "contenu d'aucun fichier contrôlé pour %s (structure ou taille seule)",
				"no file checked in its content for %s (structure or size only)"), strings.Join(rs.Unchecked, ", ")))
		}
		if v == Internal && certificat.AgentAhead(rs.Agent) {
			notes = append(notes, posteName(b)+" : "+pick(l, certificat.AheadMessage(rs.Agent),
				fmt.Sprintf("certificate produced by kura-agent %s, console on the %s series: some certificate details may be missing; update kura-ctl", rs.Agent, kit.AgentSeries)))
		}
		ref := c.Number
		if v == Internal {
			ref += pick(l, " (empreinte ", " (fingerprint ") + shortDigest(c.Digest) + ")"
		}
		rows = append(rows, []string{posteName(b), b.Name, when, resultText(l, c.Result), ref, duration, fmt.Sprintf("%d", rs.InMonth)})
	}
	if !tracked {
		s.para(NotTracked(l) + " " + pick(l, "Aucun poste de ce client n'a de clé de signature des certificats de test de restauration.", "None of this client's machines has a signing key for restore test certificates."))
		return
	}
	s.table([]string{pick(l, "Poste", "Machine"), "Bucket", pick(l, "Dernier test certifié", "Last certified test"), pick(l, "Résultat", "Result"),
		pick(l, "Certificat", "Certificate"), pick(l, "Durée du test", "Test duration"), pick(l, "Tests du mois", "Tests this month")}, rows)
	s.list(notes...)
	s.para(pick(l, "Chaque test de restauration réussi ou partiel produit sur le poste un certificat signé par la clé de ce poste ; la console vérifie la signature avant de l'enregistrer. Le test relit un échantillon des sauvegardes : il prouve que les données se restaurent, sans remplacer un audit sur place. Un test est trop ancien quand il dépasse la fréquence prévue du test plus 7 jours, ou 90 jours sans test planifié.",
		"Each successful or partial restore test produces on the machine a certificate signed with that machine's key; the console checks the signature before recording it. The test reads back a sample of the backups: it proves the data can be restored, without replacing an on-site audit. A test is too old when it exceeds the planned test frequency plus 7 days, or 90 days without a scheduled test."))
}

func resultText(l fiche.Lang, r string) string {
	switch r {
	case pra.ResultOK:
		return pick(l, "réussi", "successful")
	case pra.ResultPartial:
		return pick(l, "partiel", "partial")
	}
	return r
}

// durationText : durée lisible (« 2 h 05 min », « 45 s »).
func durationText(l fiche.Lang, seconds float64) string {
	dur := time.Duration(seconds * float64(time.Second)).Round(time.Second)
	switch {
	case dur < time.Minute:
		return fmt.Sprintf("%d s", int(dur.Seconds()))
	case dur < time.Hour:
		return fmt.Sprintf("%d min %02d s", int(dur.Minutes()), int(dur.Seconds())%60)
	case dur < 48*time.Hour:
		return fmt.Sprintf("%d h %02d min", int(dur.Hours()), int(dur.Minutes())%60)
	}
	return fmt.Sprintf(pick(l, "%d j %d h", "%d d %d h"), int(dur.Hours())/24, int(dur.Hours())%24)
}

// shortDigest : début de l'empreinte du certificat, assez pour le retrouver.
func shortDigest(d string) string {
	if len(d) > 16 {
		return d[:16] + "…"
	}
	return d
}

func missingText(l fiche.Lang, n int) string {
	if n == 1 {
		return pick(l, "1 jour sans relevé", "1 day without a reading")
	}
	return fmt.Sprintf(pick(l, "%d jours sans relevé", "%d days without a reading"), n)
}

func (r Report) totals() (start, end int64, up, down int64) {
	for _, b := range r.Buckets {
		start += b.StartBytes
		end += b.EndBytes
		up += b.UploadBytes
		down += b.DownloadBytes
	}
	return
}

// keyID : identifiant de clé tronqué (4 premiers et 4 derniers caractères).
func keyID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:4] + "…" + id[len(id)-4:]
}

// toRevoke : clé active à révoquer, et pourquoi : plus ancienne qu'une clé installée de
// son bucket (remplacée), ou remise depuis plus de 3 jours sans confirmation
// d'installation. "" : rien à faire.
func toRevoke(l fiche.Lang, keys []store.AccessKey, k store.AccessKey, issue time.Time) string {
	if k.Status != store.KeyIssued && k.Status != store.KeyInstalled {
		return ""
	}
	for _, o := range keys { // les plus récentes d'abord
		if o.ID == k.ID {
			break
		}
		if o.Status == store.KeyInstalled {
			return pick(l, "à révoquer : remplacée par ", "to revoke: replaced by ") + keyID(o.ID)
		}
	}
	if k.Status == store.KeyIssued && issue.Sub(k.CreatedAt) > jobs.KeyConfirmAfter {
		return pick(l, "à révoquer si le paquet est perdu : installation jamais confirmée", "to revoke if the package is lost: installation never confirmed")
	}
	return ""
}

func versioning(l fiche.Lang, v string) string {
	switch v {
	case "Enabled":
		return pick(l, "activé", "enabled")
	case "Suspended":
		return pick(l, "suspendu", "suspended")
	case "":
		return "—"
	}
	return pick(l, "désactivé", "disabled")
}

func objectLock(l fiche.Lang, o wasabi.ObjectLock) string {
	if !o.Enabled {
		return pick(l, "désactivé", "disabled")
	}
	mode := map[string][2]string{"GOVERNANCE": {"gouvernance", "governance"}, "COMPLIANCE": {"conformité", "compliance"}}[o.Mode]
	if mode[0] == "" {
		return pick(l, "activé, sans rétention par défaut", "enabled, no default retention")
	}
	return fmt.Sprintf(pick(l, "activé, %s, %d jours", "enabled, %s, %d days"), pick(l, mode[0], mode[1]), o.Days)
}

func posteName(b BucketReport) string {
	if b.Poste != "" {
		return b.Poste
	}
	return b.Name
}

// Doc : le rapport prêt à rendre, dans la version et la langue demandées. La version
// client ne contient ni coût Wasabi, ni marge, ni notes de poste, ni clé.
func (r Report) Doc(v Variant, l fiche.Lang, is Issue) fiche.Doc {
	if l == "" {
		l = fiche.FR
	}
	d := fiche.Doc{Lang: l, Letterhead: is.Letterhead, NoBrand: is.NoBrand}
	d.Title = pick(l, "Rapport mensuel des sauvegardes", "Monthly backup report")
	d.Subtitle = r.clientLabel() + " · " + r.Month.Label(l)
	if v == Internal {
		d.PageNote = pick(l, "Document interne, ne pas transmettre au client", "Internal document, do not send to the client")
	}
	if !r.Finished {
		d.Banners = append(d.Banners, pick(l, "Mois non terminé : aperçu seulement, chiffres partiels.", "Month not over: preview only, partial figures."))
	}
	d.Meta = []fiche.Meta{
		{Label: pick(l, "Client", "Client"), Value: r.clientLabel()},
		{Label: pick(l, "Mois couvert", "Month"), Value: fmt.Sprintf(pick(l, "%s (du %s au %s, heure de Paris)", "%s (%s to %s, Paris time)"),
			r.Month.Label(l), dayLabel(l, r.Month.Days()[0]), dayLabel(l, r.Month.Days()[len(r.Month.Days())-1]))},
		{Label: pick(l, "Date d'émission", "Issued on"), Value: date(l, is.Date)},
		{Label: pick(l, "Numéro du rapport", "Report number"), Value: r.Number()},
	}
	if is.Version > 1 {
		d.Meta = append(d.Meta, fiche.Meta{Label: pick(l, "Version", "Version"), Value: fmt.Sprintf(pick(l,
			"version %d (remplace la précédente : un relevé est arrivé depuis, ou le rapport a été produit à nouveau)",
			"version %d (replaces the previous one: a reading arrived since, or the report was produced again)"), is.Version)})
	}
	start, end, up, down := r.totals()

	// 1. Synthèse.
	s := add(&d, "synthese", pick(l, "Synthèse", "Summary"))
	evo := float64(end - start)
	evoText := size(l, evo)
	if evo >= 0 {
		evoText = "+" + evoText
	}
	if start > 0 {
		evoText += fmt.Sprintf(" (%s%s %%)", map[bool]string{true: "+", false: ""}[evo >= 0], num(l, 100*evo/float64(start), 1))
	}
	state := pick(l, "Tout est en ordre.", "Everything is in order.")
	points := r.Points(l)
	if len(points) > 0 {
		state = pick(l, "Points à voir :", "Points to check:")
	}
	s.list(
		pick(l, "Volume sauvegardé en fin de mois : ", "Backed-up volume at month end: ")+size(l, float64(end)),
		pick(l, "Évolution sur le mois : ", "Change over the month: ")+evoText,
		pick(l, "État général : ", "Overall status: ")+state,
	)
	s.list(points...)
	if len(r.Buckets) == 0 {
		s.para(pick(l, "Aucun bucket de ce client n'était suivi par la console pendant ce mois.", "No bucket of this client was tracked by the console during this month."))
	}

	// 2. Espace sauvegardé.
	s = add(&d, "espace", pick(l, "Espace sauvegardé", "Backed-up space"))
	var rows [][]string
	for _, b := range r.Buckets {
		row := []string{posteName(b), b.Name, size(l, float64(b.StartBytes)), size(l, float64(b.EndBytes)), size(l, b.AvgBytes), count(l, b.Objects)}
		if b.Recorded == 0 {
			row = []string{posteName(b), b.Name, "—", "—", "—", "—"}
		}
		rows = append(rows, row)
	}
	s.table([]string{pick(l, "Poste", "Machine"), "Bucket", pick(l, "Début du mois", "Month start"), pick(l, "Fin du mois", "Month end"),
		pick(l, "Moyenne du mois", "Monthly average"), pick(l, "Objets", "Objects")}, rows)
	var missing []string
	for _, b := range r.Buckets {
		if n := len(b.Missing); n > 0 {
			missing = append(missing, b.Name+" : "+missingText(l, n)+" ("+strings.Join(dayList(l, b.Missing), ", ")+")")
		}
	}
	if len(missing) > 0 {
		s.para(pick(l, "Jours sans relevé : la moyenne est calculée sur les jours relevés.", "Days without a reading: the average is computed on the days with a reading."))
		s.list(missing...)
	}
	s.para(pick(l, "Volumes en base 1024 (1 To = 1024 Go), comme la facturation du stockage : données sauvegardées et leurs versions.",
		"Sizes in base 1024 (1 TB = 1024 GB), as storage is billed: backed-up data and their versions."))
	for _, b := range r.Buckets {
		if b.Recorded == 0 {
			continue
		}
		top := 0.0
		for _, v := range b.Series {
			if !math.IsNaN(v) && v > top {
				top = v
			}
		}
		days := r.Month.Days()
		s.chart(fiche.Chart{Title: fmt.Sprintf(pick(l, "%s : volume jour par jour", "%s: daily volume"), b.Name), Values: b.Series,
			From: dayLabel(l, days[0]), To: dayLabel(l, days[len(days)-1]), Max: size(l, top)})
	}

	// 3. Activité.
	s = add(&d, "activite", pick(l, "Activité", "Activity"))
	s.list(
		pick(l, "Volume envoyé dans le mois (sauvegardes des postes) : ", "Uploaded this month (machine backups): ")+size(l, float64(up)),
		pick(l, "Volume téléchargé (restaurations) : ", "Downloaded (restores): ")+size(l, float64(down)),
	)

	// 4. Protection.
	s = add(&d, "protection", pick(l, "Protection", "Protection"))
	rows = nil
	for _, b := range r.Buckets {
		ver, lock, conf := "—", "—", pick(l, "réglages jamais relevés", "settings never read")
		if b.Settings != nil {
			ver, lock = versioning(l, b.Settings.Versioning), objectLock(l, b.Settings.ObjectLock)
			conf = pick(l, "conforme", "compliant")
			if len(b.Deviations) > 0 {
				var msgs []string
				for _, dv := range b.Deviations {
					msgs = append(msgs, pick(l, dv.Message, dv.Code))
				}
				conf = fmt.Sprintf(pick(l, "%d écart(s) : %s", "%d deviation(s): %s"), len(b.Deviations), strings.Join(msgs, " ; "))
			}
			conf += fmt.Sprintf(pick(l, " (relevé du %s)", " (read on %s)"), date(l, b.AuditedAt))
		}
		sheet := pick(l, "jamais remise", "never issued")
		if !b.FicheAt.IsZero() {
			sheet = date(l, b.FicheAt)
		}
		rows = append(rows, []string{b.Name, ver, lock, conf, sheet})
	}
	s.table([]string{"Bucket", pick(l, "Versioning", "Versioning"), pick(l, "Object Lock (rétention)", "Object Lock (retention)"),
		pick(l, "Conformité au modèle", "Compliance with the model"), pick(l, "Dernière fiche de restauration remise", "Last restore sheet issued")}, rows)

	// 5. et 6. : lots 2 et 3 (EVO-05, EVO-22).
	r.backupsSection(&d, l)
	r.restoreSection(&d, v, l)

	// 7. Montant du mois.
	if a := r.Amount; a != nil {
		s = add(&d, "montant", pick(l, "Montant du mois", "Amount for the month"))
		rows = nil
		if a.PerPoste != nil {
			rows = append(rows, []string{pick(l, "Postes facturés", "Billed machines"), fmt.Sprintf("%d × %s", a.Postes, euros(l, *a.PerPoste)), euros(l, float64(a.Postes)**a.PerPoste)})
		}
		if a.PerTB != nil {
			rows = append(rows, []string{pick(l, "Stockage (volume moyen du mois)", "Storage (monthly average volume)"),
				fmt.Sprintf(pick(l, "%s To × %s", "%s TB × %s"), num(l, a.BilledTB, 3), euros(l, *a.PerTB)), euros(l, round2(a.BilledTB**a.PerTB))})
		}
		if a.MinimumUsed {
			rows = append(rows, []string{pick(l, "Minimum mensuel", "Monthly minimum"), euros(l, a.Subtotal) + pick(l, " calculés", " computed"), euros(l, *a.Minimum)})
		}
		rows = append(rows, []string{pick(l, "Total HT", "Total excl. VAT"), "", euros(l, a.Total)})
		s.table([]string{"", "", pick(l, "Montant HT", "Amount excl. VAT")}, rows)
		s.para(pick(l, "Un poste est facturé s'il a été sauvegardé pendant le mois, même une partie du mois. Le volume facturé est le volume moyen du mois : un pic ponctuel ne compte pas pour le mois entier.",
			"A machine is billed if it was backed up during the month, even for part of it. The billed volume is the month's average volume: a one-off peak does not count for the whole month."))
	}

	if v == Internal {
		r.internal(&d, l, is)
	}
	d.Footer = pick(l, "Rapport produit par kura-ctl à partir des relevés de la console. Empreinte SHA-256 du contenu : ",
		"Report produced by kura-ctl from the console's readings. SHA-256 fingerprint of the content: ")
	d.Fingerprint = fingerprint(d)
	d.Footer += d.Fingerprint
	return d
}

// internal : ce qui ne sort pas de chez l'éditeur.
func (r Report) internal(d *fiche.Doc, l fiche.Lang, is Issue) {
	s := add(d, "interne", pick(l, "Coût et marge (interne)", "Cost and margin (internal)"))
	c := r.Cost
	if c.Days == 0 {
		s.para(pick(l, "Aucun relevé du compte ce mois-ci : coût Wasabi non estimé.", "No account reading this month: Wasabi cost not estimated."))
	} else {
		items := []string{
			fmt.Sprintf(pick(l, "Coût Wasabi estimé du client : %s (%d jour(s) relevé(s), %s par To)", "Estimated Wasabi cost for this client: %s (%d day(s) read, %s per TB)"),
				money(l, c.Total, c.Currency), c.Days, money(l, c.PerTB, c.Currency)),
		}
		if c.MinimumShare > 0 {
			items = append(items, fmt.Sprintf(pick(l, "dont part du minimum d'1 To du compte : %s", "of which share of the account's 1 TB minimum: %s"), money(l, c.MinimumShare, c.Currency)))
		}
		s.list(items...)
	}
	switch {
	case r.Amount == nil:
		s.warn(pick(l, "Prix de vente non réglé : régler le prix du client sur sa page pour obtenir le montant et la marge.",
			"Sale price not set: set the client's price on their page to get the amount and the margin."))
	case c.Currency != "€" && !strings.EqualFold(c.Currency, "EUR"):
		s.para(fmt.Sprintf(pick(l, "Marge non calculée : le coût Wasabi est en %s et le prix de vente en euros.", "Margin not computed: the Wasabi cost is in %s and the sale price in euros."), c.Currency))
	default:
		s.list(fmt.Sprintf(pick(l, "Marge : %s (montant %s moins coût estimé %s)", "Margin: %s (amount %s minus estimated cost %s)"),
			euros(l, r.Amount.Total-c.Total), euros(l, r.Amount.Total), euros(l, c.Total)))
	}
	var rows [][]string
	for _, b := range r.Buckets {
		rows = append(rows, []string{b.Name, size(l, b.DeletedAvgBytes)})
	}
	s.table([]string{"Bucket", pick(l, "Supprimé encore facturé (moyenne, période minimale de stockage)", "Deleted but still billed (average, minimum storage period)")}, rows)

	s = add(d, "cles", pick(l, "Clés d'accès des postes (interne)", "Machine access keys (internal)"))
	rows = nil
	for _, b := range r.Buckets {
		for _, k := range b.Keys {
			if k.Status == store.KeyDeleted {
				continue
			}
			used := pick(l, "inconnue", "unknown")
			switch {
			case !k.LastUsedAt.IsZero():
				used = date(l, k.LastUsedAt) + fmt.Sprintf(pick(l, " (relevée le %s)", " (read on %s)"), date(l, k.LastUsedReadAt))
			case !k.LastUsedReadAt.IsZero():
				used += fmt.Sprintf(pick(l, " (Wasabi n'indiquait rien le %s)", " (Wasabi showed nothing on %s)"), date(l, k.LastUsedReadAt))
			}
			rows = append(rows, []string{b.Name, keyID(k.ID), keyStatus(l, k.Status), date(l, k.CreatedAt), used, toRevoke(l, b.Keys, k, is.Date)})
		}
	}
	if len(rows) == 0 {
		s.para(pick(l, "Aucune clé de poste créée par la console.", "No machine key created by the console."))
	}
	s.table([]string{"Bucket", pick(l, "Clé", "Key"), pick(l, "État", "Status"), pick(l, "Créée le", "Created"), pick(l, "Dernière utilisation connue", "Last known use"), ""}, rows)

	s = add(d, "notes", pick(l, "Notes de poste (interne)", "Machine notes (internal)"))
	rows = nil
	for _, b := range r.Buckets {
		n := b.Notes
		if n.Empty() {
			continue
		}
		contact := strings.TrimSpace(n.ContactName + " " + n.ContactPhone)
		rows = append(rows, []string{posteName(b), contact, n.KeyHolders, n.KeyLocations, n.RestoreNotes})
	}
	if len(rows) == 0 {
		s.para(pick(l, "Aucune note de poste.", "No machine notes."))
	}
	s.table([]string{pick(l, "Poste", "Machine"), pick(l, "Contact", "Contact"), pick(l, "Détenteurs des clés", "Key holders"),
		pick(l, "Où ils les gardent", "Where they keep them"), pick(l, "Remarques", "Remarks")}, rows)
}

func keyStatus(l fiche.Lang, s string) string {
	fr := map[string]string{store.KeyIssued: "remise", store.KeyInstalled: "installée", store.KeyDeactivated: "désactivée"}
	en := map[string]string{store.KeyIssued: "issued", store.KeyInstalled: "installed", store.KeyDeactivated: "deactivated"}
	return pick(l, fr[s], en[s])
}

func dayList(l fiche.Lang, days []string) []string {
	out := make([]string, len(days))
	for i, d := range days {
		out[i] = dayLabel(l, d)
	}
	return out
}

// fingerprint : SHA-256 du contenu du document (hors empreinte), imprimé en pied de
// page : deux rapports de même empreinte disent la même chose.
func fingerprint(d fiche.Doc) string {
	d.Fingerprint = ""
	// Copie des rubriques : un jour sans relevé (NaN) ne passe pas en JSON.
	secs := make([]fiche.Section, len(d.Sections))
	for i, sec := range d.Sections {
		secs[i] = sec
		secs[i].Blocks = make([]fiche.Block, len(sec.Blocks))
		for j, bl := range sec.Blocks {
			if bl.Chart != nil {
				c := *bl.Chart
				c.Values = make([]float64, len(bl.Chart.Values))
				for k, v := range bl.Chart.Values {
					if math.IsNaN(v) {
						v = -1
					}
					c.Values[k] = v
				}
				bl.Chart = &c
			}
			secs[i].Blocks[j] = bl
		}
	}
	d.Sections = secs
	var logo string
	if d.Letterhead != nil {
		logo = string(d.Letterhead.LogoURI)
		lh := *d.Letterhead
		lh.Logo, lh.LogoURI = nil, ""
		d.Letterhead = &lh
	}
	b, _ := json.Marshal(struct {
		Doc  fiche.Doc
		Logo [32]byte
	}{d, sha256.Sum256([]byte(logo))})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// section : rubrique en cours de construction.
type section struct{ s *fiche.Section }

func add(d *fiche.Doc, id, title string) section {
	d.Sections = append(d.Sections, fiche.Section{ID: id, Title: title})
	return section{&d.Sections[len(d.Sections)-1]}
}

func (s section) para(text string) section {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Para, Text: text})
	return s
}

func (s section) warn(text string) section {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Warn, Text: text})
	return s
}

func (s section) list(items ...string) section {
	if len(items) > 0 {
		s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.List, Items: items})
	}
	return s
}

func (s section) table(head []string, rows [][]string) section {
	if len(rows) > 0 {
		s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Table, Head: head, Rows: rows})
	}
	return s
}

func (s section) chart(c fiche.Chart) section {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Graph, Chart: &c})
	return s
}
