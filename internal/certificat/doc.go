package certificat

// PDF d'un certificat de PRA importé (EVO-22, lot 4) : document fiche.Doc, en-tête de
// l'entreprise comme le rapport mensuel, sections du certificat, réglages du bucket au
// dernier relevé, encadré « Vérification », et le certificat signé joint au PDF.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// Verification : contrôle refait à la production du PDF.
type Verification struct {
	At  time.Time        // date de la vérification
	Key store.SigningKey // clé qui a signé
	OK  bool             // signature valide avec la clé de la base
	Err string           // sinon, pourquoi
}

// DocInputs : ce qu'il faut pour produire le PDF.
type DocInputs struct {
	Cert       store.Certificate // fichier signé compris
	Payload    pra.Payload
	Bucket     store.Bucket
	ClientName string
	Settings   *wasabi.Settings   // dernier relevé (nil : jamais relevé)
	Deviations []wasabi.Deviation // écarts au modèle à ce relevé
	Verify     Verification
	Letterhead *fiche.Letterhead
	NoBrand    bool
}

// Attestation : mention imposée en tête du PDF.
func Attestation(host string) string {
	return fmt.Sprintf("Ce certificat atteste qu'un test de restauration a été exécuté par l'agent Kura sur le poste %s, avec la clé de ce poste. Il ne remplace pas un audit sur place.", host)
}

// FileName : nom du PDF.
func FileName(c store.Certificate) string { return "certificat-pra-" + SafeNumber(c.Number) + ".pdf" }

// JSONName : nom du certificat signé joint.
func JSONName(c store.Certificate) string { return SafeNumber(c.Number) + pra.Ext }

// SafeNumber : numéro réduit à [A-Za-z0-9._-] pour un nom de fichier (en-tête
// Content-Disposition, pièce jointe du PDF), quel que soit le certificat importé ;
// « certificat » s'il ne reste rien.
func SafeNumber(n string) string {
	var b strings.Builder
	for _, c := range n {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteRune(c)
		case c == '.' && b.Len() > 0:
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 100 {
			break
		}
	}
	if strings.Trim(b.String(), "_") == "" {
		return "certificat"
	}
	return b.String()
}

func when(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.Local().Format("02/01/2006 à 15:04")
}

func size(b int64) string { return strings.Replace(jobs.HumanBytes(b), ".", ",", 1) }

// Doc : le certificat en document, prêt pour le PDF.
func Doc(in DocInputs) fiche.Doc {
	p, c := in.Payload, in.Cert
	d := fiche.Doc{Lang: fiche.FR, Letterhead: in.Letterhead, NoBrand: in.NoBrand,
		Title: "Certificat de test de restauration (PRA)", Subtitle: p.Number,
		Fingerprint: c.Digest}
	client := in.ClientName
	if client == "" {
		client = in.Bucket.ClientCode
	} else if in.Bucket.ClientCode != "" {
		client += " (" + in.Bucket.ClientCode + ")"
	}
	d.Meta = []fiche.Meta{
		{Label: "Client", Value: client},
		{Label: "Poste", Value: p.Host},
		{Label: "Bucket", Value: p.Bucket},
		{Label: "Numéro", Value: p.Number},
		{Label: "Date du test", Value: when(p.Test.StartedAt)},
		{Label: "Résultat", Value: ResultLabel(p.Result)},
	}
	if !in.Verify.OK {
		d.Banners = append(d.Banners, "Vérification échouée à la production de ce document : "+in.Verify.Err+".")
	} else if in.Verify.Key.Status == store.SigningRevoked {
		d.Banners = append(d.Banners, "La clé qui a signé ce certificat a été révoquée le "+when(in.Verify.Key.RevokedAt)+" : il n'a plus de valeur.")
	}

	s := add(&d, "attestation", "Attestation")
	s.para(Attestation(p.Host))

	// Résultat.
	s = add(&d, "resultat", "Résultat du test")
	how := "lancé à la main (kura-agent verify --certificate)"
	if p.Test.Scheduled {
		how = "planifié (après une sauvegarde réussie)"
	}
	s.list("Résultat : "+ResultLabel(p.Result)+orEmpty(" — ", p.Message),
		"Début : "+when(p.Test.StartedAt)+" ; fin : "+when(p.Test.EndedAt),
		"Test "+how+", identifiant "+p.RunID,
		"Certificat émis le "+when(p.IssuedAt))
	if p.System != nil {
		sys := strings.TrimSpace(p.System.Name + " " + p.System.Build)
		if sys == "" {
			sys = p.System.OS
		}
		s.list("Système du poste : " + sys + " (" + p.System.Arch + ")")
	}
	if len(p.Warnings) > 0 {
		s.warn("Avertissements du test : " + strings.Join(p.Warnings, " ; "))
	}

	// RPO.
	s = add(&d, "rpo", "Objectif de point de reprise (RPO)")
	rpo := [][]string{}
	if p.RPO.LastSuccess != nil {
		rpo = append(rpo, []string{"Dernière sauvegarde réussie avant le test", when(*p.RPO.LastSuccess) + " (" + Duration(p.RPO.LastSuccessAgeS) + " avant)"})
	} else {
		rpo = append(rpo, []string{"Dernière sauvegarde réussie avant le test", "aucune connue"})
	}
	if !p.RPO.WindowFrom.IsZero() {
		rpo = append(rpo, []string{"Période examinée", "du " + when(p.RPO.WindowFrom) + " au " + when(p.RPO.WindowTo)})
	}
	if p.RPO.Planned != nil {
		rpo = append(rpo, []string{"Sauvegardes prévues", fmt.Sprint(*p.RPO.Planned)})
	}
	rpo = append(rpo, []string{"Sauvegardes", fmt.Sprintf("%d exécutées, %d réussies", p.RPO.Executed, p.RPO.Succeeded)})
	if p.RPO.SuccessRate != nil {
		rpo = append(rpo, []string{"Taux de réussite", fmt.Sprintf("%.0f %%", *p.RPO.SuccessRate*100)})
	}
	if p.RPO.MaxGapS != nil {
		rpo = append(rpo, []string{"Plus long écart entre deux réussites", Duration(*p.RPO.MaxGapS)})
	}
	s.table([]string{"", ""}, rpo)
	s.para("Le RPO est tiré de l'historique des sauvegardes du poste : au pire, les données modifiées depuis la dernière sauvegarde réussie seraient perdues.")

	// RTO.
	s = add(&d, "rto", "Temps de restauration (RTO)")
	rto := [][]string{
		{"Durée du test", Duration(p.RTO.DurationS) + " (téléchargement " + Duration(p.RTO.DownloadS) + ")"},
		{"Volume relu depuis le bucket", fmt.Sprintf("%s, %d fichier(s)", size(p.RTO.Bytes), p.RTO.Files)},
	}
	if p.RTO.ThroughputBps > 0 {
		rto = append(rto, []string{"Débit mesuré", size(p.RTO.ThroughputBps) + "/s"})
	}
	if p.RTO.TotalBytes > 0 {
		rto = append(rto, []string{"Volume sauvegardé", fmt.Sprintf("%s, %d fichier(s)", size(p.RTO.TotalBytes), p.RTO.TotalFiles)})
	}
	if p.RTO.EstimatedFullS > 0 {
		rto = append(rto, []string{"Restauration complète estimée", Duration(p.RTO.EstimatedFullS) + " au débit mesuré"})
	}
	s.table([]string{"", ""}, rto)

	// Périmètre.
	s = add(&d, "perimetre", "Périmètre")
	var scope [][]string
	for _, j := range p.Scope.Jobs {
		name := j.ID
		if j.Name != "" {
			name = j.Name + " (" + j.ID + ")"
		}
		scope = append(scope, []string{name, j.Source, j.Destination})
	}
	s.table([]string{"Job", "Source", "Destination dans le bucket"}, scope)
	var excl []string
	for _, e := range p.Scope.Excluded {
		excl = append(excl, e.ID+" : "+e.Reason)
	}
	if len(excl) > 0 {
		s.para("Hors du test :")
		s.list(excl...)
	}

	// Contrôles.
	s = add(&d, "controles", "Contrôles")
	var jobsRows [][]string
	for _, j := range p.Jobs {
		detail := fmt.Sprintf("%d relu(s) sur %d ; contenu identique %d, source identique %d", j.Sampled, j.TotalFiles, j.ETagOK, j.SourceOK)
		var extra []string
		for n, v := range map[string]int{"différent(s)": j.Different, "illisible(s)": j.Unreadable, "non testé(s)": j.NotTested,
			"modifié(s) depuis à la source": j.SourceChanged, "écart(s) à la source": j.SourceDifferent, "en quarantaine": j.Quarantined} {
			if v > 0 {
				extra = append(extra, fmt.Sprintf("%d %s", v, n))
			}
		}
		sort.Strings(extra)
		if len(extra) > 0 {
			detail += " ; " + strings.Join(extra, ", ")
		}
		if j.ContentUnchecked {
			detail += " ; contenu d'aucun fichier contrôlé (structure ou taille seule)"
		}
		jobsRows = append(jobsRows, []string{j.ID, checkLabel(j.Result), detail})
	}
	s.table([]string{"Job", "Résultat", "Fichiers"}, jobsRows)
	var prep [][]string
	for _, pc := range p.Prepares {
		kind := pc.Type
		if pc.Engine != "" {
			kind += " " + pc.Engine
		}
		prep = append(prep, []string{pc.ID + " (" + kind + ")", checkLabel(pc.Result), fmt.Sprintf("%s, %d fichier(s)", pc.Check, pc.Files)})
	}
	s.table([]string{"Préparation", "Résultat", "Contrôle"}, prep)

	// Réglages du bucket.
	s = add(&d, "bucket", "Réglages du bucket")
	if in.Settings == nil {
		s.para("Réglages jamais relevés par la console.")
	} else {
		st := in.Settings
		rows := [][]string{
			{"Versionnement", versioning(st.Versioning)},
			{"Object Lock", objectLock(st.ObjectLock)},
			{"Anciennes versions", lifecycle(st.Lifecycle)},
			{"Suppression des versions", deny(st.Policy)},
		}
		conf := "conforme au modèle de la console"
		if len(in.Deviations) > 0 {
			var msgs []string
			for _, dv := range in.Deviations {
				msgs = append(msgs, dv.Message)
			}
			conf = fmt.Sprintf("%d écart(s) : %s", len(in.Deviations), strings.Join(msgs, " ; "))
		}
		rows = append(rows, []string{"Modèle", conf})
		s.para("Au dernier relevé de la console, le " + when(st.ReadAt) + " (pas forcément à la date du test).")
		s.table([]string{"", ""}, rows)
	}

	// Versions.
	s = add(&d, "versions", "Logiciels du poste")
	vers := [][]string{{"kura-agent", p.Versions.Agent}}
	if p.Versions.AWSCLI != "" {
		vers = append(vers, []string{"CLI AWS", p.Versions.AWSCLI})
	}
	var tools []string
	for k := range p.Versions.Tools {
		tools = append(tools, k)
	}
	sort.Strings(tools)
	for _, k := range tools {
		vers = append(vers, []string{k, p.Versions.Tools[k]})
	}
	if p.Versions.ConfigSHA256 != "" {
		vers = append(vers, []string{"Configuration (SHA-256)", p.Versions.ConfigSHA256})
	}
	s.table([]string{"", ""}, vers)

	// Vérification.
	s = add(&d, "verification", "Vérification")
	state := "signature valide"
	if !in.Verify.OK {
		state = "ÉCHEC : " + in.Verify.Err
	}
	s.code("",
		"Clé du poste      "+c.Fingerprint,
		"Empreinte         "+c.Digest,
		"Signature         Ed25519, "+state,
		"Vérifié le        "+when(in.Verify.At)+" par kura-ctl",
		"Importé le        "+when(c.ImportedAt))
	s.para("Le certificat signé est joint à ce PDF (" + JSONName(c) + ", panneau des pièces jointes du lecteur). Sur le poste ou ailleurs, « kura-agent certificate --verify " + JSONName(c) + " --key <clé publique> » le revérifie ; « kura-agent certificate --public-key » sur le poste affiche l'empreinte de sa clé.")

	d.Attachments = []fiche.Attachment{{Name: JSONName(c), Desc: "Certificat de PRA signé (" + p.Number + ")", Mime: "application/json", Data: c.Signed, Mod: p.IssuedAt}}
	return d
}

func orEmpty(sep, s string) string {
	if s == "" {
		return ""
	}
	return sep + s
}

func checkLabel(r string) string {
	switch r {
	case "ok":
		return "réussi"
	case "partial":
		return "partiel"
	case "failed":
		return "échec"
	case "structure_only":
		return "structure seule"
	case "not_tested":
		return "non testé"
	}
	return r
}

func versioning(v string) string {
	switch v {
	case "Enabled":
		return "activé"
	case "Suspended":
		return "suspendu"
	case "":
		return "—"
	}
	return "désactivé"
}

func objectLock(o wasabi.ObjectLock) string {
	if !o.Enabled {
		return "désactivé"
	}
	mode := map[string]string{"GOVERNANCE": "gouvernance", "COMPLIANCE": "conformité"}[o.Mode]
	if mode == "" {
		return "activé, sans rétention par défaut"
	}
	return fmt.Sprintf("activé, %s, %d jours", mode, o.Days)
}

func lifecycle(l wasabi.Lifecycle) string {
	if !l.Present || l.NoncurrentDays == 0 {
		return "gardées sans limite"
	}
	return fmt.Sprintf("supprimées après %d jours", l.NoncurrentDays)
}

func deny(p wasabi.Policy) string {
	if p.DenyVersionDeletion {
		return "refusée par la stratégie du bucket"
	}
	return "non refusée par la stratégie du bucket"
}

// section : rubrique en cours de construction.
type section struct{ s *fiche.Section }

func add(d *fiche.Doc, id, title string) section {
	d.Sections = append(d.Sections, fiche.Section{ID: id, Title: title})
	return section{&d.Sections[len(d.Sections)-1]}
}

func (s section) para(text string) {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Para, Text: text})
}

func (s section) warn(text string) {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Warn, Text: text})
}

func (s section) list(items ...string) {
	if len(items) > 0 {
		s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.List, Items: items})
	}
}

func (s section) table(head []string, rows [][]string) {
	if len(rows) > 0 {
		s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Table, Head: head, Rows: rows})
	}
}

func (s section) code(title string, lines ...string) {
	s.s.Blocks = append(s.s.Blocks, fiche.Block{Kind: fiche.Code, Text: title, Lines: lines})
}
