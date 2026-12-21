package web

// Certificats de PRA importés (EVO-22, lot 3). L'éditeur dépose ou colle le
// .kura-pra.json produit par le poste ; la console le vérifie (certificat.Check),
// montre un aperçu, puis le garde après la saisie du nom du bucket. Aucune écriture
// chez Wasabi.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/E-C-G/kura-agent/pkg/pra"
	"github.com/E-C-G/kura-ctl/internal/certificat"
	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/poste"
	"github.com/E-C-G/kura-ctl/internal/rapport"
	"github.com/E-C-G/kura-ctl/internal/store"
	"github.com/E-C-G/kura-ctl/internal/wasabi"
)

// certSummary : chiffres d'un certificat, mis en forme pour les pages.
type certSummary struct {
	Number, Result, ResultClass string
	TestedAt, EndedAt           time.Time
	Scheduled                   bool
	LastSuccess                 time.Time // RPO : dernière sauvegarde réussie avant le test
	LastSuccessAge              string
	SuccessRate                 string // sur la fenêtre du RPO ("" : inconnu)
	MaxGap                      string
	Duration, EstimatedFull     string // RTO
	Throughput                  string
	Files                       int
	Bytes                       int64
	Agent                       string
	Warnings                    []string
	Message                     string
	Unchecked                   string // jobs « ok » sans fichier contrôlé dans son contenu, séparés par « , »
	Ahead                       string // kura-agent plus récent que la série de la console
}

func summarize(p pra.Payload) certSummary {
	s := certSummary{Number: p.Number, Result: certificat.ResultLabel(p.Result), ResultClass: "badge ok",
		TestedAt: p.Test.StartedAt, EndedAt: p.Test.EndedAt, Scheduled: p.Test.Scheduled,
		Duration: certificat.Duration(p.RTO.DurationS), Files: p.RTO.Files, Bytes: p.RTO.Bytes,
		Agent: p.Versions.Agent, Warnings: p.Warnings, Message: p.Message, Unchecked: strings.Join(certificat.UncheckedJobs(p), ", ")}
	if certificat.AgentAhead(p.Versions.Agent) {
		s.Ahead = certificat.AheadMessage(p.Versions.Agent)
	}
	if p.Result == pra.ResultPartial {
		s.ResultClass = "badge sev-moyenne"
	}
	if p.RPO.LastSuccess != nil {
		s.LastSuccess = *p.RPO.LastSuccess
		s.LastSuccessAge = certificat.Duration(p.RPO.LastSuccessAgeS)
	}
	if p.RPO.SuccessRate != nil {
		s.SuccessRate = strings.Replace(fmt.Sprintf("%.0f %%", *p.RPO.SuccessRate*100), ".", ",", 1)
	}
	if p.RPO.MaxGapS != nil {
		s.MaxGap = certificat.Duration(*p.RPO.MaxGapS)
	}
	if p.RTO.EstimatedFullS > 0 {
		s.EstimatedFull = certificat.Duration(p.RTO.EstimatedFullS)
	}
	if p.RTO.ThroughputBps > 0 {
		s.Throughput = frNum(jobs.HumanBytes(p.RTO.ThroughputBps)) + "/s"
	}
	return s
}

type certImport struct {
	Bucket  store.Bucket
	Text    string
	Err     string
	Preview bool
	Sum     certSummary
	Digest  string
	Key     store.SigningKey
}

// KuraCtlReleases : versions publiées de la console.
const KuraCtlReleases = "https://github.com/E-C-G/kura-ctl/releases"

const certFormMax = pra.MaxSize + 64<<10

func (s *Server) certImportPage(w http.ResponseWriter, r *http.Request) {
	b, err := s.Store.Bucket(r.Context(), r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, r, "cert_import", view{Title: "Importer un certificat de PRA · " + b.Name, Nav: "buckets", Data: certImport{Bucket: b}})
}

// certText : fichier déposé, sinon texte collé.
func certText(r *http.Request) (string, error) {
	if f, _, err := r.FormFile("fichier"); err == nil {
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, pra.MaxSize+1))
		if err != nil {
			return "", err
		}
		if len(data) > 0 {
			return string(data), nil
		}
	}
	return r.FormValue("certificat"), nil
}

func (s *Server) certImportSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d := certImport{Bucket: b}
	show := func(msg string) {
		d.Err = msg
		s.render(w, r, "cert_import", view{Title: "Importer un certificat de PRA · " + b.Name, Nav: "buckets", Data: d})
	}
	r.Body = http.MaxBytesReader(w, r.Body, certFormMax)
	if err := r.ParseMultipartForm(certFormMax); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		show("Certificat refusé, rien n'a été gardé : fichier de plus de 1 Mio, pas un certificat de PRA.")
		return
	}
	text, err := certText(r)
	if err != nil {
		show("Certificat illisible : " + err.Error() + ".")
		return
	}
	d.Text = strings.TrimSpace(text)
	if d.Text == "" {
		show("Rien à importer : déposer le fichier .kura-pra.json du poste, ou coller son contenu.")
		return
	}
	confirm := r.FormValue("etape") == "confirmer"
	keys, err := s.Store.SigningKeys(ctx, b.Name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	c, err := certificat.Check([]byte(d.Text), certificat.Inputs{Bucket: b, Keys: keys, Now: s.now(),
		Seen: func(id string) (bool, error) { return s.Store.CertificateSeen(ctx, b.Name, id) }})
	var refused *certificat.Refused
	if errors.As(err, &refused) {
		if confirm {
			_ = s.Store.Audit(ctx, "certificat de PRA importé", b.Name, store.ResultError, "refusé : "+refused.Reason)
		}
		show("Certificat refusé, rien n'a été gardé : " + refused.Reason + ".")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d.Preview, d.Sum, d.Digest, d.Key = true, summarize(c.Payload), c.Digest, c.Key
	if !confirm {
		show("")
		return
	}
	if r.FormValue("seen") != c.Digest {
		show("Le certificat a changé depuis l'aperçu : vérifier l'aperçu ci-dessous, puis confirmer à nouveau.")
		return
	}
	if !confirmed(r, b) {
		show("Certificat non importé : pour confirmer, retaper exactement le nom du bucket.")
		return
	}
	if err := s.Store.AddCertificate(ctx, c.Record()); errors.Is(err, store.ErrCertificateSeen) {
		show("Certificat refusé, rien n'a été gardé : test " + c.Payload.RunID + " déjà importé.")
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	_ = s.Store.Audit(ctx, "certificat de PRA importé", b.Name, store.ResultOK,
		fmt.Sprintf("n° %s, test %s du %s, %s, empreinte du certificat %s, clé %s", c.Payload.Number, c.Payload.RunID,
			dateTimeFR(c.Payload.Test.StartedAt), certificat.ResultLabel(c.Payload.Result), c.Digest, c.Key.Fingerprint))
	s.flash(r, "Certificat de PRA "+c.Payload.Number+" importé : signature, poste et date vérifiés.")
	redirect(w, r, "/buckets/"+b.Name+"#certificats")
}

// certPanel : certificats d'un bucket, sur sa page.
type certPanel struct {
	Certs      []certRow
	Error      string
	Status     certStatus
	HasSigning bool // une clé de signature en service
}

type certRow struct {
	store.Certificate
	ResultLabel string
	// RevokedAt : la clé qui a signé ce certificat est révoquée depuis cette date ; le
	// certificat reste en base et téléchargeable, mais ne compte plus.
	RevokedAt time.Time
	Revoked   bool
}

// certStatus : état du dernier certificat d'un poste, pour la page et la vue d'ensemble.
type certStatus struct {
	Last      store.Certificate
	Has       bool
	Stale     bool          // trop ancien
	None      bool          // poste équipé d'une clé depuis plus que le seuil, sans certificat
	StaleFor  time.Duration // seuil
	StaleDays int
	Message   string // "" : rien à signaler
	Note      string // information sans alerte (certificats plus récents écartés)
	// Ahead : le dernier certificat vient d'un kura-agent d'une série plus récente que
	// celle de la console (« mettre à jour kura-ctl ») ; "" : rien à signaler.
	Ahead string
}

// certStatusOf : seuil = fréquence du test planifié du poste + 7 jours, ou 90 jours.
// Les certificats d'une clé révoquée sont écartés (certificat.LastValid) : le dernier
// test retenu est le plus récent d'une clé valable. « Aucun certificat » vise les
// postes qui ont une clé de signature en service depuis plus que ce seuil (un poste
// sans clé ne peut pas en produire), ceux dont tous les certificats sont écartés, et
// ceux dont la seule clé est révoquée.
func (s *Server) certStatusOf(ctx context.Context, b store.Bucket, certs []store.Certificate, keys []store.SigningKey) certStatus {
	var every time.Duration
	if pc, err := s.Store.PosteConfig(ctx, b.Name); err == nil {
		if plan, ok := poste.VerifyOf(pc.YAML, b.Platform); ok {
			every = plan.Every
		}
	}
	st := certStatus{StaleFor: certificat.StaleAfter(every)}
	st.StaleDays = int(st.StaleFor.Hours() / 24)
	now := s.now()
	revoked := certificat.Revocations(keys)
	last, skipped, revokedAt := certificat.LastValid(certs, revoked)
	if last != nil {
		st.Last, st.Has = *last, true
		if full, err := s.Store.Certificate(ctx, b.Name, last.Digest); err == nil {
			if agent := certificat.AgentOf(full.Signed); certificat.AgentAhead(agent) {
				st.Ahead = certificat.AheadMessage(agent)
			}
		}
		if now.Sub(last.TestedAt) > st.StaleFor {
			st.Stale = true
			st.Message = fmt.Sprintf("certificat de PRA trop ancien : dernier test certifié le %s (seuil %d jours)", dateFR(last.TestedAt), st.StaleDays)
		}
		if skipped > 0 && st.Message == "" {
			// Un test plus récent existe mais ne compte pas : le dire, sans alerte.
			st.Note = fmt.Sprintf("%d certificat(s) plus récent(s) écarté(s) : clé de signature révoquée le %s", skipped, dateFR(revokedAt))
		}
		return st
	}
	if skipped > 0 {
		st.None = true
		st.Message = fmt.Sprintf("certificats de PRA écartés : clé de signature révoquée le %s ; aucun test valable depuis", dateFR(revokedAt))
		return st
	}
	var since time.Time
	inService := false
	for _, k := range keys {
		if k.Status == store.SigningActive || k.Status == store.SigningReplaced {
			inService = inService || k.Status == store.SigningActive
			if since.IsZero() || k.ActivatedAt.Before(since) {
				since = k.ActivatedAt
			}
		}
	}
	if !since.IsZero() && now.Sub(since) > st.StaleFor {
		st.None = true
		st.Message = fmt.Sprintf("aucun certificat de PRA importé, clé de signature en service depuis le %s", dateFR(since))
		return st
	}
	if !inService && len(revoked) > 0 && since.IsZero() {
		var at time.Time
		for _, t := range revoked {
			if t.After(at) {
				at = t
			}
		}
		st.None = true
		st.Message = fmt.Sprintf("aucune clé de signature en service (révoquée le %s) : aucun certificat de PRA possible, remettre au poste un paquet qui en porte une", dateFR(at))
	}
	return st
}

func (s *Server) certPanelFor(ctx context.Context, b store.Bucket) certPanel {
	var p certPanel
	certs, err := s.Store.Certificates(ctx, b.Name)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	keys, err := s.Store.SigningKeys(ctx, b.Name)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	for _, k := range keys {
		p.HasSigning = p.HasSigning || k.Status == store.SigningActive
	}
	revoked := certificat.Revocations(keys)
	for _, c := range certs {
		at, rev := revoked[c.Fingerprint]
		p.Certs = append(p.Certs, certRow{Certificate: c, ResultLabel: certificat.ResultLabel(c.Result), Revoked: rev, RevokedAt: at})
	}
	p.Status = s.certStatusOf(ctx, b, certs, keys)
	return p
}

// certAlerts : certificats trop anciens, écartés (clé révoquée) et postes équipés
// sans certificat, pour la vue d'ensemble ; même règle que la page du bucket.
func (s *Server) certAlerts(ctx context.Context, buckets []jobs.BucketSummary) []jobs.Alert {
	var out []jobs.Alert
	for _, bs := range buckets {
		certs, err := s.Store.Certificates(ctx, bs.Name)
		if err != nil {
			continue
		}
		keys, err := s.Store.SigningKeys(ctx, bs.Name)
		if err != nil || (len(certs) == 0 && len(keys) == 0) {
			continue
		}
		st := s.certStatusOf(ctx, bs.Bucket, certs, keys)
		if st.Message != "" {
			out = append(out, jobs.Alert{Severity: wasabi.Medium, Bucket: bs.Name, Message: st.Message,
				Link: "/buckets/" + bs.Name + "/certificats/importer", LinkText: "Importer un certificat"})
		}
		if st.Ahead != "" {
			out = append(out, jobs.Alert{Severity: wasabi.Info, Bucket: bs.Name, Message: st.Ahead,
				Link: KuraCtlReleases, LinkText: "versions de kura-ctl"})
		}
	}
	return out
}

// certPDF : PDF d'un certificat importé, produit à la demande (EVO-22, lot 4) :
// signature revérifiée avec la clé de la base, réglages du bucket au dernier relevé,
// en-tête de l'entreprise, certificat signé joint.
func (s *Server) certPDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	b, err := s.Store.Bucket(ctx, r.PathValue("name"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	c, err := s.Store.Certificate(ctx, b.Name, r.PathValue("digest"))
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	in, err := s.certDocInputs(ctx, b, c)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := certificat.Doc(in)
	_ = s.Store.Audit(ctx, "PDF du certificat de PRA", b.Name, store.ResultOK,
		fmt.Sprintf("n° %s, empreinte %s, signature %s", c.Number, c.Digest, map[bool]string{true: "valide", false: "invalide : " + in.Verify.Err}[in.Verify.OK]))
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="`+certificat.FileName(c)+`"`)
	_, _ = w.Write(d.PDF(s.now()))
}

func (s *Server) certDocInputs(ctx context.Context, b store.Bucket, c store.Certificate) (certificat.DocInputs, error) {
	in := certificat.DocInputs{Cert: c, Bucket: b, Verify: certificat.Verification{At: s.now()}}
	if cl, err := s.Store.Client(ctx, b.ClientCode); err == nil {
		in.ClientName = cl.Name
	}
	keys, err := s.Store.SigningKeys(ctx, b.Name)
	if err != nil {
		return in, err
	}
	for _, k := range keys {
		if k.Fingerprint == c.Fingerprint {
			in.Verify.Key = k
		}
	}
	_, in.Payload, err = pra.Parse(c.Signed)
	if err != nil {
		in.Verify.Err = "certificat illisible dans la base"
	} else if pub, err := pra.ParsePublicKey(in.Verify.Key.PublicKey); err != nil {
		in.Verify.Err = "clé du poste absente de la base"
	} else if p, err := pra.Verify(c.Signed, pub); err != nil {
		in.Verify.Err = err.Error()
	} else {
		in.Payload, in.Verify.OK = p, true
	}
	if b.SettingsJSON != "" {
		var st wasabi.Settings
		if json.Unmarshal([]byte(b.SettingsJSON), &st) == nil {
			in.Settings = &st
		}
	}
	if b.DeviationsJSON != "" {
		_ = json.Unmarshal([]byte(b.DeviationsJSON), &in.Deviations)
	}
	co, err := rapport.LoadCompany(ctx, s.Store)
	if err != nil {
		return in, err
	}
	in.Letterhead, in.NoBrand = co.Letterhead(fiche.FR), co.NoBrand
	return in, nil
}
