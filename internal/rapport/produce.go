package rapport

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/pdf"
	"github.com/E-C-G/kura-ctl/internal/store"
)

// MaxLogo : taille maximale du logo de l'en-tête.
const MaxLogo = 500 << 10

// Réglages de l'en-tête (table settings). Le logo y est gardé en base64.
const (
	setName    = "report_company_name"
	setAddress = "report_company_address"
	setPhone   = "report_company_phone"
	setEmail   = "report_company_email"
	setSIRET   = "report_company_siret"
	setWeb     = "report_company_web"
	setLogo    = "report_company_logo"
	setNoBrand = "pdf_no_kura_brand" // "1" : PDF sans la marque « Sauvegarde Kura » (EVO-35)
)

// Company : en-tête complet de l'entreprise, réglé une fois dans la console. Chaque
// champ est facultatif.
type Company struct {
	Name, Address, Phone, Email, SIRET, Web string
	Logo                                    []byte // PNG ou JPEG ; vide : en-tête en texte seul
	NoBrand                                 bool   // PDF remis en marque blanche, sans « Sauvegarde Kura »
}

// LoadCompany lit l'en-tête des réglages.
func LoadCompany(ctx context.Context, st *store.Store) (Company, error) {
	var c Company
	for _, f := range []struct {
		key string
		dst *string
	}{{setName, &c.Name}, {setAddress, &c.Address}, {setPhone, &c.Phone}, {setEmail, &c.Email}, {setSIRET, &c.SIRET}, {setWeb, &c.Web}} {
		v, err := st.Setting(ctx, f.key, "")
		if err != nil {
			return c, err
		}
		*f.dst = v
	}
	nb, err := st.Setting(ctx, setNoBrand, "")
	if err != nil {
		return c, err
	}
	c.NoBrand = nb == "1"
	logo, err := st.Setting(ctx, setLogo, "")
	if err != nil || logo == "" {
		return c, err
	}
	c.Logo, err = base64.StdEncoding.DecodeString(logo)
	return c, err
}

// SaveCompany enregistre les champs texte de l'en-tête (le logo à part : SaveLogo).
func SaveCompany(ctx context.Context, st *store.Store, c Company) error {
	nb := ""
	if c.NoBrand {
		nb = "1"
	}
	for k, v := range map[string]string{setName: c.Name, setAddress: c.Address, setPhone: c.Phone, setEmail: c.Email, setSIRET: c.SIRET, setWeb: c.Web, setNoBrand: nb} {
		if err := st.SetSetting(ctx, k, v); err != nil {
			return err
		}
	}
	return nil
}

// CheckLogo vérifie un logo avant de l'enregistrer : PNG ou JPEG, 500 Ko au plus,
// lisible par internal/pdf.
func CheckLogo(b []byte) error {
	if len(b) > MaxLogo {
		return fmt.Errorf("logo de %d Ko : 500 Ko au plus", (len(b)+1023)/1024)
	}
	_, err := pdf.Decode(b)
	return err
}

// SaveLogo enregistre le logo (vide : le retire).
func SaveLogo(ctx context.Context, st *store.Store, b []byte) error {
	if len(b) > 0 {
		if err := CheckLogo(b); err != nil {
			return err
		}
	}
	return st.SetSetting(ctx, setLogo, base64.StdEncoding.EncodeToString(b))
}

// Letterhead : l'en-tête prêt à rendre (nil si rien n'est réglé).
func (c Company) Letterhead(l fiche.Lang) *fiche.Letterhead {
	lh := &fiche.Letterhead{}
	if c.Name != "" {
		lh.Lines = append(lh.Lines, c.Name)
	}
	for _, a := range strings.Split(c.Address, "\n") {
		if a = strings.TrimSpace(a); a != "" {
			lh.Lines = append(lh.Lines, a)
		}
	}
	join := func(parts ...string) {
		var keep []string
		for i := 0; i+1 < len(parts); i += 2 {
			if parts[i+1] != "" {
				keep = append(keep, parts[i]+parts[i+1])
			}
		}
		if len(keep) > 0 {
			lh.Lines = append(lh.Lines, strings.Join(keep, " · "))
		}
	}
	join(pick(l, "Tél. ", "Phone "), c.Phone, "", c.Email)
	join("SIRET ", c.SIRET, "", c.Web)
	if len(c.Logo) > 0 {
		if img, err := pdf.Decode(c.Logo); err == nil {
			lh.Logo = img
			lh.LogoURI = template.URL("data:" + http.DetectContentType(c.Logo) + ";base64," + base64.StdEncoding.EncodeToString(c.Logo))
		}
	}
	if lh.Empty() {
		return nil
	}
	return lh
}

// ErrNotFinished : un mois en cours ne se produit pas en PDF.
var ErrNotFinished = errors.New("mois non terminé : le rapport se prévisualise mais ne se produit pas en PDF avant la fin du mois (heure de Paris)")

// IssueDay : date d'émission d'un rapport produit à l'instant now : le jour, à minuit
// heure de Paris. Le PDF ne dépend que des données et de ce jour : la console et la
// commande kura-ctl report produisent le même fichier.
func IssueDay(now time.Time) time.Time {
	t := now.In(Paris)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, Paris)
}

// PDF : le document en PDF, daté du jour d'émission.
func PDF(d fiche.Doc, issue time.Time) []byte { return d.PDF(issue) }

// FileName : nom du PDF, <code client>-<mois>.pdf (et -interne pour la version interne).
func FileName(code string, m Month, v Variant) string {
	if v == Internal {
		return fmt.Sprintf("%s-%s-interne.pdf", code, m)
	}
	return fmt.Sprintf("%s-%s.pdf", code, m)
}

// Produced : un rapport produit.
type Produced struct {
	Name    string
	PDF     []byte
	SHA256  string
	Version int
	Report  Report
}

// Produce calcule le rapport d'un client, le met en PDF et le note dans report_issued
// et au journal d'audit. how : console, zip du mois, commande. Refus pour un mois non
// terminé. La console et la commande passent toutes deux par ici.
func Produce(ctx context.Context, st *store.Store, code string, m Month, v Variant, l fiche.Lang, now time.Time, how string) (Produced, error) {
	r, err := Build(ctx, st, code, m, now)
	if err != nil {
		return Produced{}, err
	}
	if !r.Finished {
		return Produced{}, ErrNotFinished
	}
	ver, err := st.NextReportVersion(ctx, code, m.String(), string(v))
	if err != nil {
		return Produced{}, err
	}
	co, err := LoadCompany(ctx, st)
	if err != nil {
		return Produced{}, err
	}
	issue := IssueDay(now)
	b := PDF(r.Doc(v, l, Issue{Date: issue, Version: ver, Letterhead: co.Letterhead(l), NoBrand: co.NoBrand}), issue)
	sum := sha256.Sum256(b)
	p := Produced{Name: FileName(code, m, v), PDF: b, SHA256: hex.EncodeToString(sum[:]), Version: ver, Report: r}
	if err := st.AddReportIssued(ctx, store.ReportIssued{Client: code, Month: m.String(), Variant: string(v), Lang: string(l),
		Version: ver, SHA256: p.SHA256, How: how}); err != nil {
		return Produced{}, err
	}
	return p, nil
}

// ProduceMonth : la version client de tous les clients pour le mois, dans un zip (un
// PDF par client, <code client>-<mois>.pdf). La version interne n'y est jamais. Un
// client sans prix réglé y est quand même, sans la section montant. Un client sans
// aucun bucket suivi pendant le mois n'y est pas.
func ProduceMonth(ctx context.Context, st *store.Store, m Month, l fiche.Lang, now time.Time, how string) ([]byte, []Produced, error) {
	if !m.Finished(now) {
		return nil, nil, ErrNotFinished
	}
	clients, err := st.Clients(ctx)
	if err != nil {
		return nil, nil, err
	}
	var done []Produced
	for _, c := range clients {
		r, err := Build(ctx, st, c.Code, m, now)
		if err != nil {
			return nil, nil, err
		}
		if len(r.Buckets) == 0 {
			continue
		}
		p, err := Produce(ctx, st, c.Code, m, ForClient, l, now, how)
		if err != nil {
			return nil, nil, fmt.Errorf("%s : %w", c.Code, err)
		}
		done = append(done, p)
	}
	if len(done) == 0 {
		return nil, nil, fmt.Errorf("aucun client n'avait de bucket suivi en %s : rien à produire", m)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, p := range done {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: p.Name, Method: zip.Deflate, Modified: IssueDay(now)})
		if err != nil {
			return nil, nil, err
		}
		if _, err := w.Write(p.PDF); err != nil {
			return nil, nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), done, nil
}

// ZipName : nom du zip du mois.
func ZipName(m Month) string { return fmt.Sprintf("rapports-%s.zip", m) }
