package web

// EVO-13 : rapport mensuel par client (lot 1). Page Rapports (aperçu HTML, PDF en
// version client ou interne, zip du mois), page du client (prix de vente, rapports
// produits), en-tête de l'entreprise dans les réglages. Tout vient de la base : rien
// n'est lu ni écrit chez Wasabi.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/E-C-G/kura-ctl/internal/fiche"
	"github.com/E-C-G/kura-ctl/internal/jobs"
	"github.com/E-C-G/kura-ctl/internal/rapport"
	"github.com/E-C-G/kura-ctl/internal/store"
)

type reportsView struct {
	Clients []store.Client
	Client  string
	Month   string
	Lang    fiche.Lang
	Variant rapport.Variant
	Doc     *fiche.Doc // aperçu (nil : aucun client choisi)
	Error   string
	Issued  []store.ReportIssued
}

// reportParams : client, mois (par défaut le mois précédent), langue et version.
func (s *Server) reportParams(get func(string) string) (code string, m rapport.Month, l fiche.Lang, v rapport.Variant, err error) {
	code = strings.TrimSpace(get("client"))
	l, v = fiche.ParseLang(get("langue")), rapport.ParseVariant(get("version"))
	m = rapport.Previous(s.now())
	if ms := strings.TrimSpace(get("mois")); ms != "" {
		m, err = rapport.ParseMonth(ms)
	}
	return
}

func (s *Server) reportsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code, m, l, v, perr := s.reportParams(r.URL.Query().Get)
	d := reportsView{Client: code, Month: m.String(), Lang: l, Variant: v}
	var err error
	if d.Clients, err = s.Store.Clients(ctx); err != nil {
		s.fail(w, r, err)
		return
	}
	d.Issued, _ = s.Store.ReportsIssued(ctx, "")
	if len(d.Issued) > 20 {
		d.Issued = d.Issued[:20]
	}
	if perr != nil {
		d.Error = perr.Error()
	} else if code != "" {
		doc, err := s.reportPreview(ctx, code, m, l, v)
		if err != nil {
			d.Error = err.Error()
		} else {
			d.Doc = &doc
		}
	}
	s.render(w, r, "rapports", view{Title: "Rapports", Nav: "reports", Data: d})
}

// reportPreview : le rapport tel qu'il serait produit aujourd'hui (version à venir).
func (s *Server) reportPreview(ctx context.Context, code string, m rapport.Month, l fiche.Lang, v rapport.Variant) (fiche.Doc, error) {
	rep, err := rapport.Build(ctx, s.Store, code, m, s.now())
	if errors.Is(err, store.ErrNoClient) {
		return fiche.Doc{}, fmt.Errorf("client %q inconnu de la console", code)
	}
	if err != nil {
		return fiche.Doc{}, err
	}
	ver, _ := s.Store.NextReportVersion(ctx, code, m.String(), string(v))
	co, _ := rapport.LoadCompany(ctx, s.Store)
	return rep.Doc(v, l, rapport.Issue{Date: rapport.IssueDay(s.now()), Version: ver, Letterhead: co.Letterhead(l), NoBrand: co.NoBrand}), nil
}

// reportPDF : produit le PDF (noté dans report_issued et au journal d'audit).
func (s *Server) reportPDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code, m, l, v, err := s.reportParams(r.PostFormValue)
	back := fmt.Sprintf("/rapports?client=%s&mois=%s&langue=%s&version=%s", code, m, l, v)
	if from := r.PostFormValue("retour"); from == "client" {
		back = "/clients/" + code
	}
	if err == nil {
		var p rapport.Produced
		p, err = rapport.Produce(ctx, s.Store, code, m, v, l, s.now(), "console")
		if err == nil {
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="`+p.Name+`"`)
			_, _ = w.Write(p.PDF)
			return
		}
	}
	if errors.Is(err, store.ErrNoClient) {
		http.NotFound(w, r)
		return
	}
	s.flash(r, "Rien n'a été produit : "+err.Error()+".")
	redirect(w, r, back)
}

// reportsZip : version client de tous les clients pour le mois, un PDF par client.
func (s *Server) reportsZip(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, m, l, _, err := s.reportParams(r.PostFormValue)
	if err == nil {
		var zip []byte
		zip, _, err = rapport.ProduceMonth(ctx, s.Store, m, l, s.now(), "zip du mois")
		if err == nil {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="`+rapport.ZipName(m)+`"`)
			_, _ = w.Write(zip)
			return
		}
	}
	s.flash(r, "Rien n'a été produit : "+err.Error()+".")
	redirect(w, r, fmt.Sprintf("/rapports?mois=%s&langue=%s", m, l))
}

// --- page du client ------------------------------------------------------------------

type clientView struct {
	Client  store.Client
	Buckets []store.Bucket
	Price   store.SalePrice
	Issued  []store.ReportIssued
	Month   string      // mois proposé pour produire un rapport
	HC      hcCounts    // dernière sauvegarde des postes suivis (EVO-05)
	Rows    []bucketRow // buckets suivis, avec leur dernière sauvegarde (EVO-35)
	Cur     string
}

func (s *Server) clientPage(w http.ResponseWriter, r *http.Request) {
	d, ok := s.clientData(w, r)
	if !ok {
		return
	}
	s.render(w, r, "client", view{Title: d.Client.Code, Nav: "clients", Data: d})
}

func (s *Server) clientData(w http.ResponseWriter, r *http.Request) (clientView, bool) {
	ctx := r.Context()
	c, err := s.Store.Client(ctx, r.PathValue("code"))
	if errors.Is(err, store.ErrNoClient) {
		http.NotFound(w, r)
		return clientView{}, false
	}
	if err != nil {
		s.fail(w, r, err)
		return clientView{}, false
	}
	d := clientView{Client: c, Month: rapport.Previous(s.now()).String()}
	if d.Buckets, err = s.Store.ClientBuckets(ctx, c.Code); err == nil {
		if d.Price, err = s.Store.SalePrice(ctx, c.Code); err == nil {
			d.Issued, err = s.Store.ReportsIssued(ctx, c.Code)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return clientView{}, false
	}
	var tracked []store.Bucket
	for _, b := range d.Buckets {
		if b.RemovedAt.IsZero() {
			tracked = append(tracked, b)
		}
	}
	d.HC = s.hcCountsFor(ctx, tracked)
	p := s.pricing(ctx)
	d.Cur = p.Currency
	if ov, err := jobs.BuildOverview(ctx, s.Store, p, s.now()); err == nil {
		rows, _ := s.overviewRows(ctx, ov)
		for _, row := range rows {
			if row.ClientCode == c.Code {
				d.Rows = append(d.Rows, row)
			}
		}
	}
	return d, true
}

// parsePrice : prix en euros HT (virgule ou point) ; vide : non réglé.
func parsePrice(label, v string) (*float64, error) {
	v = strings.TrimSpace(strings.Replace(strings.TrimSuffix(strings.TrimSpace(v), "€"), ",", ".", 1))
	if v == "" {
		return nil, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || f < 0 || f > 1e6 {
		return nil, fmt.Errorf("%s invalide : un montant en euros HT, par exemple 12,50", label)
	}
	f = math.Round(f*100) / 100
	return &f, nil
}

func priceText(p *float64) string {
	if p == nil {
		return ""
	}
	return strings.Replace(strconv.FormatFloat(*p, 'f', 2, 64), ".", ",", 1)
}

// priceLabel : un prix pour l'aperçu et le journal.
func priceLabel(p *float64) string {
	if p == nil {
		return "non réglé"
	}
	return priceText(p) + " €"
}

func priceSummary(p store.SalePrice) string {
	return fmt.Sprintf("forfait par poste %s, prix par To %s, minimum %s", priceLabel(p.PerPoste), priceLabel(p.PerTB), priceLabel(p.Minimum))
}

func readPrice(get func(string) string, prefix string) (store.SalePrice, error) {
	var p store.SalePrice
	var err error
	if p.PerPoste, err = parsePrice("forfait par poste", get(prefix+"per_poste")); err != nil {
		return p, err
	}
	if p.PerTB, err = parsePrice("prix par To", get(prefix+"per_tb")); err != nil {
		return p, err
	}
	if p.Minimum, err = parsePrice("minimum", get(prefix+"minimum")); err != nil {
		return p, err
	}
	if p.Minimum != nil && !p.Set() {
		return p, errors.New("un minimum sans forfait par poste ni prix par To : régler au moins l'un des deux")
	}
	return p, nil
}

type pricePreview struct {
	Client   store.Client
	Old, New store.SalePrice
	OldText  string
	NewText  string
}

// pricePreviewSubmit : aperçu du changement de prix, avant confirmation.
func (s *Server) pricePreviewSubmit(w http.ResponseWriter, r *http.Request) {
	d, ok := s.clientData(w, r)
	if !ok {
		return
	}
	p, err := readPrice(r.PostFormValue, "")
	if err != nil {
		s.render(w, r, "client", view{Title: d.Client.Code, Nav: "clients", Error: "Rien n'a été enregistré : " + err.Error() + ".", Data: d})
		return
	}
	if p.Equal(d.Price) {
		s.flash(r, "Prix inchangé : rien à enregistrer.")
		redirect(w, r, "/clients/"+d.Client.Code)
		return
	}
	s.render(w, r, "client_price", view{Title: d.Client.Code, Nav: "clients", Data: pricePreview{Client: d.Client, Old: d.Price, New: p,
		OldText: priceSummary(d.Price), NewText: priceSummary(p)}})
}

// priceApply : écriture du prix confirmé, relecture et ligne d'audit (ancienne et
// nouvelle valeur). Refus si le prix a changé depuis l'aperçu.
func (s *Server) priceApply(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, ok := s.clientData(w, r)
	if !ok {
		return
	}
	code := d.Client.Code
	refuse := func(msg string) {
		_ = s.Store.Audit(ctx, "prix de vente", code, store.ResultError, msg)
		s.render(w, r, "client", view{Title: code, Nav: "clients", Error: "Rien n'a été enregistré : " + msg, Data: d})
	}
	p, err := readPrice(r.PostFormValue, "")
	if err != nil {
		refuse(err.Error() + ".")
		return
	}
	old, err := readPrice(r.PostFormValue, "old_")
	if err != nil || !old.Equal(d.Price) {
		refuse("le prix a changé depuis l'aperçu ; relire le prix actuel et recommencer.")
		return
	}
	if strings.TrimSpace(r.PostFormValue("confirm")) != code {
		refuse("confirmation incorrecte : retaper le code du client.")
		return
	}
	if err := s.Store.SetSalePrice(ctx, code, p); err != nil {
		s.fail(w, r, err)
		return
	}
	got, err := s.Store.SalePrice(ctx, code)
	if err != nil || !got.Equal(p) {
		_ = s.Store.Audit(ctx, "prix de vente", code, store.ResultError, "relecture différente de l'écriture : "+priceSummary(got))
		s.render(w, r, "client", view{Title: code, Nav: "clients", Error: "Le prix relu diffère de celui écrit : vérifier ci-dessous.", Data: d})
		return
	}
	_ = s.Store.Audit(ctx, "prix de vente", code, store.ResultOK, "avant : "+priceSummary(d.Price)+" ; après : "+priceSummary(got))
	s.flash(r, "Prix de vente enregistré et relu.")
	redirect(w, r, "/clients/"+code)
}

// --- en-tête de l'entreprise ---------------------------------------------------------------

// companySubmit : en-tête des rapports (coordonnées, logo PNG ou JPEG de 500 Ko au plus).
func (s *Server) companySubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	again := func(msg string) {
		s.render(w, r, "settings", view{Title: "Réglages", Nav: "settings", Error: "Rien n'a été enregistré : " + msg, Data: s.settingsData(ctx)})
	}
	r.Body = http.MaxBytesReader(w, r.Body, rapport.MaxLogo+64<<10)
	if err := r.ParseMultipartForm(rapport.MaxLogo + 64<<10); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		again("formulaire trop gros : logo de 500 Ko au plus.")
		return
	}
	c := rapport.Company{Name: trim(r, "name"), Address: strings.ReplaceAll(trim(r, "address"), "\r\n", "\n"), Phone: trim(r, "phone"),
		Email: trim(r, "email"), SIRET: trim(r, "siret"), Web: trim(r, "web"), NoBrand: r.FormValue("kura_brand") != "1"}
	for label, v := range map[string]string{"raison sociale": c.Name, "adresse": c.Address, "téléphone": c.Phone, "e-mail": c.Email, "SIRET": c.SIRET, "site web": c.Web} {
		if len(v) > 500 {
			again(label + " trop long (500 caractères au plus).")
			return
		}
		if err := fiche.CheckNote(label, v); err != nil {
			again(err.Error() + ".")
			return
		}
	}
	var logo []byte
	newLogo := false
	if f, _, err := r.FormFile("logo"); err == nil {
		logo, err = io.ReadAll(io.LimitReader(f, rapport.MaxLogo+1))
		f.Close()
		if err != nil {
			again(err.Error() + ".")
			return
		}
		if len(logo) > 0 {
			if err := rapport.CheckLogo(logo); err != nil {
				again(err.Error() + ".")
				return
			}
			newLogo = true
		}
	}
	if err := rapport.SaveCompany(ctx, s.Store, c); err != nil {
		s.fail(w, r, err)
		return
	}
	detail := "coordonnées de l'en-tête des rapports"
	switch {
	case newLogo:
		if err := rapport.SaveLogo(ctx, s.Store, logo); err != nil {
			again(err.Error() + ".")
			return
		}
		detail += fmt.Sprintf(", nouveau logo (%d Ko)", (len(logo)+1023)/1024)
	case r.PostFormValue("remove_logo") == "1":
		_ = rapport.SaveLogo(ctx, s.Store, nil)
		detail += ", logo retiré"
	}
	_ = s.Store.Audit(ctx, "réglages", "en-tête des rapports", store.ResultOK, detail)
	s.flash(r, "En-tête des rapports enregistré.")
	redirect(w, r, "/settings")
}
